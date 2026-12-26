package server

// Archive deferral (BOS-1380).
//
// Archiving a session kills every chat's tmux pane and removes the worktree, so
// an archive that lands while one of the session's chats is mid-turn tears the
// worktree out from under a working agent. That happened on two routes: an
// in-session merge triggering archive-after-merge, and a session archiving
// itself. The deferrer sits in front of the immediate executor
// (Server.ArchiveSessionAndNotify): a request for a session with a busy chat is
// recorded as pending and runs once every chat is idle; a request for a session
// whose chats are all idle runs immediately, exactly as before.
//
// Pending archives live in memory only, and a daemon restart drops them. That
// is deliberate: merge-driven archives are re-derived after a restart by the
// merged-but-unarchived sweep and the display poller, which now route through
// this seam too, and an explicit `boss archive` (or a self-archive) lost to a
// restart simply leaves the session unarchived, which loses no data and can be
// re-issued. The pending window is one agent turn.
//
// The same deferrer type also backs FinishUnattendedRun (BOS-1508; see
// finish_run.go): a second instance with a finalize executor, a longer fire
// budget, and an extra settled predicate (agent-log quiet window) consulted
// after the chat-busy check.

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/recurser/bossalib/archiverefusal"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"

	"github.com/recurser/bossd/internal/session"
	"github.com/recurser/bossd/internal/status"
)

// requesterSettle is how long after an archive request the requesting chat is
// still treated as busy unless the tracker has observed it settle. The chat
// that asked to archive its own session is mid-turn by definition, even when
// the tmux poller has not yet marked it WORKING; without this window a poller
// lag lets a self-archive kill its own caller (the BOS-1372 hazard).
const requesterSettle = 10 * time.Second

// stallReleasesArchiveAfter is how long the tracker must have seen a chat's
// stall without a break before the stall stops that chat blocking an archive.
// The stall flag itself is advisory and fires after 5 minutes of awaiting the
// model, but healthy model replies and compactions both run past 5 minutes (up
// to 10 in the measured data, and a few replies arrived normally after 17 to 21
// minutes), and archiving kills the chat's panes. So a stall releases an
// archive only once nothing has happened for 35 minutes in all. Time the
// machine spends asleep does not count: either the monotonic clock skips it or
// the marker goes stale across it and the stall's start resets on wake.
const stallReleasesArchiveAfter = 30 * time.Minute

// archiveDeferralInterval is the fallback re-evaluation tick. Not every
// transition that frees a session fires the chat-status hook (a deleted chat,
// a tracker entry going stale, a requester's settle window elapsing), so the
// loop re-checks pending sessions on this cadence as well as on a nudge.
const archiveDeferralInterval = 5 * time.Second

// errArchiveAborted is what joiners of an in-flight archive see when its
// executor panicked instead of returning.
var errArchiveAborted = errors.New("archive aborted")

// ArchiveRequest carries the options of one archive request.
type ArchiveRequest struct {
	// Force archives now even if a chat is working.
	Force bool
	// RequesterAgentSessionID is the chat that made the request, when the
	// request comes from inside a session. It is treated as busy until the
	// tracker records it settled (see requesterSettle).
	RequesterAgentSessionID string
	// Automatic marks a request no person or agent made by hand. It archives
	// only when nothing in the worktree would be lost.
	Automatic bool
	// DiscardFiles consents to deleting files that exist nowhere else. Force
	// does not imply it.
	DiscardFiles bool
}

// archiveRule is what an archive checks before it removes the worktree.
type archiveRule int

const (
	// ruleRequested refuses to delete what no branch keeps: a person or agent
	// asked, without consenting to lose files. The zero value, so an archive
	// that names no rule is checked.
	ruleRequested archiveRule = iota
	// ruleDiscard checks nothing: a request consented to losing the files.
	ruleDiscard
	// ruleAutomatic refuses unless nothing at all would be lost.
	ruleAutomatic
)

// ArchiveOutcome reports what an archive request did.
type ArchiveOutcome struct {
	// Archived is true when the archive ran synchronously.
	Archived bool
	// Pending is true when the archive is deferred until every chat is idle.
	Pending bool
	// BlockingAgentSessionID names the chat a pending archive is waiting on.
	BlockingAgentSessionID string
	// BlockingStalledFor is how long that chat has been flagged as making no
	// progress, or zero when it is not stalled.
	BlockingStalledFor time.Duration
}

// archiveChatLister is the slice of db.AgentChatStore the deferrer reads.
type archiveChatLister interface {
	ListBySession(ctx context.Context, sessionID string) ([]*domain.AgentChat, error)
}

// archiveSessionGetter is the slice of db.SessionStore the deferrer reads.
type archiveSessionGetter interface {
	Get(ctx context.Context, id string) (*models.Session, error)
}

// archivingFlagger is the slice of status.DisplayTracker the deferrer writes:
// the flag that surfaces as Session.archive_pending ("Archiving…").
type archivingFlagger interface {
	SetArchiving(sessionID string, archiving bool)
}

// pendingArchive is one deferred archive. requesters maps each requesting
// chat's agent session id to when its latest request was accepted. gen changes
// on every write to the entry, so a decision made from a copy of it can be
// checked against the entry as it stands before anything is claimed.
type pendingArchive struct {
	requesters map[string]time.Time
	gen        uint64
	// isManual records that at least one request was made by hand, so the
	// requested rule applies rather than the automatic one.
	isManual bool
	// isDiscardingFiles records that a request consented to losing files.
	isDiscardingFiles bool
}

// inflightArchive is an archive that has been claimed and is executing. A
// request arriving while one is in flight joins it instead of running a second
// archive; err is set before done closes.
type inflightArchive struct {
	done chan struct{}
	err  error
	// rule selects the executor.
	rule archiveRule
}

// archiveDeferrer holds pending archives and fires each once its session's
// chats are all idle. Every dependency is optional except execute: a nil chat
// lister or tracker means no chat can be observed busy.
type archiveDeferrer struct {
	chats    archiveChatLister
	tracker  *status.Tracker
	display  archivingFlagger
	sessions archiveSessionGetter
	execute  func(ctx context.Context, sessionID string) error
	// executeRequested runs an archive requested without consent to lose
	// files, and executeAutomatic one every request for which was automatic;
	// nil means execute, which checks nothing.
	executeRequested func(ctx context.Context, sessionID string) error
	executeAutomatic func(ctx context.Context, sessionID string) error
	// precheck refuses a requested archive before it is left waiting on a busy
	// chat; onHeld records why a waiting one was refused when its turn came.
	// Both are optional.
	precheck func(ctx context.Context, sessionID string) error
	onHeld   func(ctx context.Context, sessionID string, hold pb.AutoArchiveHold)
	// requestedHolds are the sessions whose hold came from a requested archive
	// that was refused with nobody to answer it (session id -> struct{}).
	requestedHolds sync.Map
	logger         zerolog.Logger
	// settled is an optional extra gate consulted once no chat is busy: a
	// non-empty result names the chat the session is still waiting on. The
	// archive instance leaves it nil; the finish instance uses it for the
	// agent-log quiet window.
	settled func(ctx context.Context, sessionID string) (string, error)

	now      func() time.Time
	interval time.Duration
	// fireBudget bounds one fired archive, detached from any caller.
	fireBudget time.Duration

	// mu guards pending, inflight and seq. Deciding to fire a session and
	// claiming it (removing its pending entry, adding it to inflight) happen
	// in one critical section, checked against the gen the decision read, so
	// exactly one path archives a session and no accepted requester guard is
	// skipped.
	mu       sync.Mutex
	pending  map[string]*pendingArchive
	inflight map[string]*inflightArchive
	// holds counts, per session, work that needs the worktree to outlive a
	// merge: the operator merge's tracker bookkeeping runs in it. A held
	// session's archive is recorded pending and fires after the last release.
	holds map[string]int
	seq   uint64
	nudge chan struct{}
}

func newArchiveDeferrer(
	chats archiveChatLister,
	tracker *status.Tracker,
	display archivingFlagger,
	sessions archiveSessionGetter,
	execute func(ctx context.Context, sessionID string) error,
	logger zerolog.Logger,
) *archiveDeferrer {
	return &archiveDeferrer{
		chats:      chats,
		tracker:    tracker,
		display:    display,
		sessions:   sessions,
		execute:    execute,
		logger:     logger,
		now:        time.Now,
		interval:   archiveDeferralInterval,
		fireBudget: archiveRPCBudget,
		pending:    map[string]*pendingArchive{},
		inflight:   map[string]*inflightArchive{},
		holds:      map[string]int{},
		nudge:      make(chan struct{}, 1),
	}
}

// request archives sessionID now when no chat is busy (or Force is set), and
// otherwise records a pending archive and raises the archiving flag. Repeated
// requests for one session share a single pending entry, and a request that
// arrives while the session's archive is already executing joins it.
func (d *archiveDeferrer) request(ctx context.Context, sessionID string, req ArchiveRequest) (ArchiveOutcome, error) {
	acceptedAt := d.now()
	isPrechecked := false
	for {
		if err := ctx.Err(); err != nil {
			return ArchiveOutcome{}, err
		}
		d.mu.Lock()
		if f, ok := d.inflight[sessionID]; ok {
			d.mu.Unlock()
			outcome, err := d.join(ctx, f)
			if errors.Is(err, errArchiveHeld) && !req.Automatic {
				continue
			}
			return outcome, err
		}
		if req.Force {
			rule := d.ruleLocked(sessionID, req)
			delete(d.pending, sessionID)
			f := d.claimLocked(sessionID)
			f.rule = rule
			d.mu.Unlock()
			return d.runClaimed(ctx, sessionID, f)
		}
		gen, requesters := d.requestersLocked(sessionID, req.RequesterAgentSessionID, acceptedAt)
		d.mu.Unlock()

		blocking, err := d.blockingFor(ctx, sessionID, requesters)
		if err != nil {
			return ArchiveOutcome{}, err
		}

		d.mu.Lock()
		if _, running := d.inflight[sessionID]; running || d.genLocked(sessionID) != gen {
			// The entry changed while we evaluated (another request added a
			// requester or claimed the archive, the sweep claimed it, a cancel
			// dropped it): decide again against what stands now.
			d.mu.Unlock()
			continue
		}
		if blocking == "" && d.holds[sessionID] == 0 {
			// Nothing is busy, including any earlier requester still pending.
			rule := d.ruleLocked(sessionID, req)
			delete(d.pending, sessionID)
			f := d.claimLocked(sessionID)
			f.rule = rule
			d.mu.Unlock()
			return d.runClaimed(ctx, sessionID, f)
		}
		// About to wait. A request that would be refused now is refused now,
		// while nothing has been stopped or recorded for it.
		if !isPrechecked && !req.Automatic && d.precheck != nil && d.ruleLocked(sessionID, req) == ruleRequested {
			d.mu.Unlock()
			if err := d.precheck(ctx, sessionID); err != nil {
				return ArchiveOutcome{}, err
			}
			isPrechecked = true
			continue
		}
		d.recordPendingLocked(sessionID, req, requesters)
		d.mu.Unlock()
		if d.display != nil {
			d.display.SetArchiving(sessionID, true)
		}
		d.logger.Info().
			Str("session", sessionID).
			Str("blocking_agent_session_id", blocking).
			Msg("request deferred until every chat settles")
		return ArchiveOutcome{Pending: true, BlockingAgentSessionID: blocking, BlockingStalledFor: d.stalledFor(blocking, d.now())}, nil
	}
}

// stalledFor reports how long the tracker has seen id stalled without a break,
// or zero when it is not stalled.
func (d *archiveDeferrer) stalledFor(id string, now time.Time) time.Duration {
	if d.tracker == nil {
		return 0
	}
	since, stalled := d.tracker.StalledSince(id)
	if !stalled {
		return 0
	}
	return now.Sub(since)
}

// requestersLocked returns the pending entry's gen (0 when there is none) and
// a copy of its requesters plus requester, accepted at acceptedAt. A repeat
// request from a chat already recorded takes the newer acceptance time: each
// self-archive request is made mid-turn, so it earns a fresh settle window.
// Callers hold d.mu.
func (d *archiveDeferrer) requestersLocked(sessionID, requester string, acceptedAt time.Time) (uint64, map[string]time.Time) {
	out := map[string]time.Time{}
	var gen uint64
	if entry, ok := d.pending[sessionID]; ok {
		gen = entry.gen
		for id, at := range entry.requesters {
			out[id] = at
		}
	}
	if requester != "" {
		if prev, seen := out[requester]; !seen || acceptedAt.After(prev) {
			out[requester] = acceptedAt
		}
	}
	return gen, out
}

// recordPendingLocked records the pending archive, or joins the one already
// waiting. Callers hold d.mu.
func (d *archiveDeferrer) recordPendingLocked(sessionID string, req ArchiveRequest, requesters map[string]time.Time) {
	entry, ok := d.pending[sessionID]
	if !ok {
		entry = &pendingArchive{requesters: map[string]time.Time{}}
		d.pending[sessionID] = entry
	}
	for id, at := range requesters {
		if prev, seen := entry.requesters[id]; !seen || at.After(prev) {
			entry.requesters[id] = at
		}
	}
	d.seq++
	entry.gen = d.seq
	entry.isManual = entry.isManual || !req.Automatic
	entry.isDiscardingFiles = entry.isDiscardingFiles || req.DiscardFiles
}

// ruleLocked is the rule for an archive claimed now: req, joined by whatever
// is pending. Callers hold d.mu.
func (d *archiveDeferrer) ruleLocked(sessionID string, req ArchiveRequest) archiveRule {
	joined := pendingArchive{isManual: !req.Automatic, isDiscardingFiles: req.DiscardFiles}
	if entry, ok := d.pending[sessionID]; ok {
		joined.isManual = joined.isManual || entry.isManual
		joined.isDiscardingFiles = joined.isDiscardingFiles || entry.isDiscardingFiles
	}
	return joined.rule()
}

// rule is the executor the requests recorded so far add up to.
func (p *pendingArchive) rule() archiveRule {
	switch {
	case p.isDiscardingFiles:
		return ruleDiscard
	case p.isManual:
		return ruleRequested
	default:
		return ruleAutomatic
	}
}

// executeClaim executes a claimed archive with the executor its requests call for.
func (d *archiveDeferrer) executeClaim(ctx context.Context, sessionID string, f *inflightArchive) error {
	switch {
	case f.rule == ruleRequested && d.executeRequested != nil:
		return d.executeRequested(ctx, sessionID)
	case f.rule == ruleAutomatic && d.executeAutomatic != nil:
		return d.executeAutomatic(ctx, sessionID)
	default:
		return d.execute(ctx, sessionID)
	}
}

// clearArchiving ends the "archiving" a waiting request raised, for an archive
// that was refused and so never reached the lifecycle that clears it.
func (d *archiveDeferrer) clearArchiving(sessionID string) {
	if d.display != nil {
		d.display.SetArchiving(sessionID, false)
	}
}

// runIfIdle claims sessionID's archive and runs fn, only when nothing is
// pending, executing or holding it and no chat is busy. Otherwise it returns
// errArchiveHeld without running fn: a rule-driven archive is never deferred.
func (d *archiveDeferrer) runIfIdle(ctx context.Context, sessionID string, fn func() error) (err error) {
	blocking, err := d.blockingFor(ctx, sessionID, nil)
	if err != nil {
		return err
	}
	d.mu.Lock()
	_, pending := d.pending[sessionID]
	_, running := d.inflight[sessionID]
	if blocking != "" || pending || running || d.holds[sessionID] > 0 {
		d.mu.Unlock()
		return errArchiveHeld
	}
	f := d.claimLocked(sessionID)
	d.mu.Unlock()
	err = errArchiveAborted
	defer func() { d.finish(sessionID, f, err) }()
	err = fn()
	return err
}

// genLocked returns the pending entry's gen, or 0 when there is none. Callers
// hold d.mu.
func (d *archiveDeferrer) genLocked(sessionID string) uint64 {
	if entry, ok := d.pending[sessionID]; ok {
		return entry.gen
	}
	return 0
}

// hold keeps sessionID from being archived, except by a forced archive, until
// release runs. A request made meanwhile is recorded pending and fires once
// the last hold is released. nil-safe, for servers built without deferrers.
func (d *archiveDeferrer) hold(sessionID string) (release func()) {
	if d == nil {
		return func() {}
	}
	d.mu.Lock()
	d.holds[sessionID]++
	d.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			d.mu.Lock()
			if d.holds[sessionID]--; d.holds[sessionID] <= 0 {
				delete(d.holds, sessionID)
			}
			d.mu.Unlock()
			d.signal()
		})
	}
}

// errInFlight is returned by unlessInFlight when sessionID's request is
// already executing.
var errInFlight = errors.New("already running")

// unlessInFlight runs fn while no request for sessionID is executing, and
// holds d.mu so none can start until fn returns. It returns errInFlight,
// without running fn, when one is executing.
func (d *archiveDeferrer) unlessInFlight(sessionID string, fn func() error) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.inflight[sessionID]; ok {
		return errInFlight
	}
	return fn()
}

// claimLocked marks sessionID's archive in flight. Callers hold d.mu and have
// checked that none is already in flight.
func (d *archiveDeferrer) claimLocked(sessionID string) *inflightArchive {
	f := &inflightArchive{done: make(chan struct{})}
	d.inflight[sessionID] = f
	return f
}

// finish records a claimed archive's result and releases the claim.
func (d *archiveDeferrer) finish(sessionID string, f *inflightArchive, err error) {
	d.mu.Lock()
	f.err = err
	if d.inflight[sessionID] == f {
		delete(d.inflight, sessionID)
	}
	d.mu.Unlock()
	close(f.done)
}

// runClaimed executes a claimed archive synchronously on the caller's ctx.
func (d *archiveDeferrer) runClaimed(ctx context.Context, sessionID string, f *inflightArchive) (outcome ArchiveOutcome, err error) {
	// Release the claim even if execute panics, so joiners are not stranded.
	err = errArchiveAborted
	defer func() { d.finish(sessionID, f, err) }()
	err = d.executeClaim(ctx, sessionID, f)
	if errors.Is(err, errArchiveHeld) {
		d.clearArchiving(sessionID)
	}
	if err != nil {
		return ArchiveOutcome{}, err
	}
	return ArchiveOutcome{Archived: true}, nil
}

// join waits for an in-flight archive and reports its result.
func (d *archiveDeferrer) join(ctx context.Context, f *inflightArchive) (ArchiveOutcome, error) {
	select {
	case <-f.done:
	case <-ctx.Done():
		return ArchiveOutcome{}, ctx.Err()
	}
	if f.err != nil {
		return ArchiveOutcome{}, f.err
	}
	return ArchiveOutcome{Archived: true}, nil
}

// blockingFor returns what sessionID is waiting on: the first busy chat, or,
// when none is busy and a settled predicate is set, whatever that predicate
// reports. "" means the session may fire.
func (d *archiveDeferrer) blockingFor(ctx context.Context, sessionID string, requesters map[string]time.Time) (string, error) {
	blocking, err := d.blockingChat(ctx, sessionID, requesters)
	if err != nil || blocking != "" || d.settled == nil {
		return blocking, err
	}
	return d.settled(ctx, sessionID)
}

// blockingChat returns the agent session id of the first busy chat of
// sessionID in sorted order, or "" when none is busy.
func (d *archiveDeferrer) blockingChat(ctx context.Context, sessionID string, requesters map[string]time.Time) (string, error) {
	if d.chats == nil {
		return "", nil
	}
	chats, err := d.chats.ListBySession(ctx, sessionID)
	if err != nil {
		return "", err
	}
	ids := make([]string, 0, len(chats))
	for _, c := range chats {
		if c != nil && c.AgentSessionID != "" {
			ids = append(ids, c.AgentSessionID)
		}
	}
	sort.Strings(ids)
	var entries map[string]*status.Entry
	if d.tracker != nil {
		entries = d.tracker.GetBatch(ids)
	}
	now := d.now()
	for _, id := range ids {
		// A requester that is not one of this session's chats is not killed by
		// the archive, so it gets no guard.
		if acceptedAt, ok := requesters[id]; ok {
			if d.requesterBusy(id, entries[id], acceptedAt, now) {
				return id, nil
			}
			continue
		}
		if d.chatBusy(id, entries[id], now) {
			return id, nil
		}
	}
	return "", nil
}

// chatBusy reports whether a chat is mid-turn: its RAW tracker status (before
// PromoteWaiting, so a WAITING chat promoted from WORKING still counts) is
// WORKING or LIMITED and it has not been stalled for stallReleasesArchiveAfter.
// A stale entry already reads STOPPED and a chat with no entry is not busy.
func (d *archiveDeferrer) chatBusy(id string, e *status.Entry, now time.Time) bool {
	if e == nil {
		return false
	}
	if e.Status != pb.ChatStatus_CHAT_STATUS_WORKING && e.Status != pb.ChatStatus_CHAT_STATUS_LIMITED {
		return false
	}
	return !d.stalledTooLong(id, now)
}

// stalledTooLong reports whether the tracker has seen the chat stalled, without
// a break, for at least stallReleasesArchiveAfter.
func (d *archiveDeferrer) stalledTooLong(id string, now time.Time) bool {
	return d.stalledFor(id, now) >= stallReleasesArchiveAfter
}

// requesterBusy reports whether the requesting chat still counts as busy. It
// does until the tracker records a non-WORKING, non-LIMITED status for it
// received at least requesterSettle after the request was accepted. After the
// settle window a chat the tracker has no live reading for (no entry, or a
// STOPPED one) is not observed by anything and does not block; nor does a
// requester stalled for stallReleasesArchiveAfter.
func (d *archiveDeferrer) requesterBusy(id string, e *status.Entry, acceptedAt, now time.Time) bool {
	settledAt := acceptedAt.Add(requesterSettle)
	if now.Before(settledAt) {
		return true
	}
	if e == nil || e.Status == pb.ChatStatus_CHAT_STATUS_STOPPED {
		return false
	}
	if d.stalledTooLong(id, now) {
		return false
	}
	if e.Status == pb.ChatStatus_CHAT_STATUS_WORKING || e.Status == pb.ChatStatus_CHAT_STATUS_LIMITED {
		return true
	}
	return e.ReceivedAt.Before(settledAt)
}

// signal wakes the loop without blocking. Safe before Run starts.
func (d *archiveDeferrer) signal() {
	select {
	case d.nudge <- struct{}{}:
	default:
	}
}

// has reports whether sessionID has a pending archive.
func (d *archiveDeferrer) has(sessionID string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.pending[sessionID]
	return ok
}

// cancel drops a pending archive and clears the archiving flag. It reports
// whether there was one.
func (d *archiveDeferrer) cancel(sessionID string) bool {
	if !d.drop(sessionID) {
		return false
	}
	if d.display != nil {
		d.display.SetArchiving(sessionID, false)
	}
	d.logger.Info().Str("session", sessionID).Msg("pending archive cancelled")
	return true
}

// drop removes the pending entry without touching the archiving flag.
func (d *archiveDeferrer) drop(sessionID string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.pending[sessionID]
	delete(d.pending, sessionID)
	return ok
}

// pendingSnapshot is a copy of one pending entry as the sweep read it.
type pendingSnapshot struct {
	gen        uint64
	requesters map[string]time.Time
}

// snapshot returns the pending session ids (sorted) and a copy of each entry.
func (d *archiveDeferrer) snapshot() ([]string, map[string]pendingSnapshot) {
	d.mu.Lock()
	defer d.mu.Unlock()
	ids := make([]string, 0, len(d.pending))
	snaps := make(map[string]pendingSnapshot, len(d.pending))
	for id, entry := range d.pending {
		ids = append(ids, id)
		cp := make(map[string]time.Time, len(entry.requesters))
		for r, at := range entry.requesters {
			cp[r] = at
		}
		snaps[id] = pendingSnapshot{gen: entry.gen, requesters: cp}
	}
	sort.Strings(ids)
	return ids, snaps
}

// run is the deferrer's single loop. It re-evaluates every pending session on
// a nudge or the fallback tick and fires each one whose chats are all idle.
// Fired archives are handed to track so the daemon's archive drain joins them.
// On ctx cancellation it drops every pending entry (they are not durable) and
// returns; it launches nothing after that, which is what lets main.go join it
// as an archive producer before the drain closes.
func (d *archiveDeferrer) run(ctx context.Context, track session.ArchiveWorkerTracker) {
	ticker := time.NewTicker(d.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			d.dropAll()
			return
		case <-d.nudge:
		case <-ticker.C:
		}
		d.sweep(ctx, track)
	}
}

// dropAll empties the pending set without clearing flags: it runs only at
// shutdown, when nothing renders them anymore.
func (d *archiveDeferrer) dropAll() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pending = map[string]*pendingArchive{}
}

// sweep evaluates every pending session once.
func (d *archiveDeferrer) sweep(ctx context.Context, track session.ArchiveWorkerTracker) {
	ids, snaps := d.snapshot()
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		if d.sessions != nil {
			sess, err := d.sessions.Get(ctx, id)
			if errors.Is(err, domain.ErrNotFound) || (err == nil && (sess == nil || sess.ArchivedAt != nil)) {
				// Gone or already archived by another path: nothing to wait for.
				d.cancel(id)
				continue
			}
			if err != nil {
				d.logger.Warn().Err(err).Str("session", id).Msg("pending archive: session lookup failed")
				continue
			}
		}
		blocking, err := d.blockingFor(ctx, id, snaps[id].requesters)
		if err != nil {
			d.logger.Warn().Err(err).Str("session", id).Msg("pending archive: chat lookup failed")
			continue
		}
		if blocking != "" {
			continue
		}
		// Claim only the entry this evaluation read. A request that changed it
		// meanwhile (a new requester guard) or a cancel that dropped it wins;
		// a changed entry is re-evaluated on the next pass.
		d.mu.Lock()
		if d.holds[id] > 0 {
			// Releasing the last hold wakes the loop again.
			d.mu.Unlock()
			continue
		}
		entry, ok := d.pending[id]
		if !ok || entry.gen != snaps[id].gen {
			d.mu.Unlock()
			if ok {
				d.signal()
			}
			continue
		}
		delete(d.pending, id)
		var f *inflightArchive
		if _, busy := d.inflight[id]; !busy {
			f = d.claimLocked(id)
			f.rule = entry.rule()
		}
		d.mu.Unlock()
		if f != nil {
			d.fire(id, f, track)
		}
	}
}

// fire launches the archive for sessionID detached from any caller, bounded by
// fireBudget, and hands its completion to track. Lifecycle.ArchiveSession owns
// the archiving flag from here: its deferred clear ends the spinner on both
// success and failure. A failure is logged and not retried; for merged
// sessions the reconcile sweep re-requests on its next tick.
func (d *archiveDeferrer) fire(sessionID string, f *inflightArchive, track session.ArchiveWorkerTracker) {
	done := safego.Go(d.logger, func() {
		ctx, cancel := context.WithTimeout(context.Background(), d.fireBudget)
		defer cancel()
		err := errArchiveAborted
		defer func() { d.finish(sessionID, f, err) }()
		err = d.executeClaim(ctx, sessionID, f)
		if errors.Is(err, errArchiveHeld) {
			d.clearArchiving(sessionID)
			if hold, _, ok := archiverefusal.From(err); ok && d.onHeld != nil {
				d.onHeld(ctx, sessionID, hold)
			}
			return
		}
		if err != nil {
			d.logger.Warn().Err(err).Str("session", sessionID).Msg("deferred archive failed")
			return
		}
		d.logger.Info().Str("session", sessionID).Msg("deferred archive completed")
	})
	if track != nil {
		track(sessionID, done)
	}
}

// --- Server surface ---

// initDeferrers captures the server's dependencies during construction.
func (s *Server) initDeferrers() {
	var chats archiveChatLister
	if s.agentChats != nil {
		chats = s.agentChats
	}
	var display archivingFlagger
	if s.displayTracker != nil {
		display = s.displayTracker
	}
	var sessions archiveSessionGetter
	if s.sessions != nil {
		sessions = s.sessions
	}
	s.archiveDeferrer = newArchiveDeferrer(chats, s.chatStatus, display, sessions, s.ArchiveSessionAndNotify, s.logger)
	s.archiveDeferrer.executeAutomatic = s.archiveUnlessAtRisk
	s.archiveDeferrer.executeRequested = s.archiveUnlessLosingFiles
	s.archiveDeferrer.precheck = s.requestedArchiveRefusal
	s.archiveDeferrer.onHeld = s.holdRequestedArchive
	logger := s.logger.With().Str("deferrer", "finish").Logger()
	// Pending finishes must not set the session's archiving flag.
	s.finishDeferrer = newArchiveDeferrer(chats, s.chatStatus, nil, sessions, s.finishRunNow, logger)
	s.finishDeferrer.fireBudget = finishRunBudget
	if s.lifecycle != nil {
		s.finishDeferrer.settled = s.lifecycle.UnattendedRunQuiet
	}
}

func (s *Server) archiveDeferral() *archiveDeferrer {
	return s.archiveDeferrer
}

// RequestArchive is the single entry point for archiving a session. With no
// busy chat (or with Force) it archives synchronously via
// ArchiveSessionAndNotify; otherwise it defers the archive until every chat is
// idle and reports the chat it is waiting on.
func (s *Server) RequestArchive(ctx context.Context, sessionID string, req ArchiveRequest) (ArchiveOutcome, error) {
	outcome, err := s.archiveDeferral().request(ctx, sessionID, req)
	// An agent archiving its own session may have nobody reading the refusal,
	// so the session shows why it is still there.
	if hold, _, ok := archiverefusal.From(err); ok && s.isSessionChat(ctx, sessionID, req.RequesterAgentSessionID) {
		s.holdRequestedArchive(ctx, sessionID, hold)
	}
	return outcome, err
}

// RequestArchiveAutomatic adapts RequestArchive to the session.Archiver
// shape the automatic archive paths take (archive-after-merge, the dependabot
// auto-archive, the merged-row sweep). A deferred archive is a success.
func (s *Server) RequestArchiveAutomatic(ctx context.Context, sessionID string) error {
	_, err := s.RequestArchive(ctx, sessionID, ArchiveRequest{Automatic: true})
	if errors.Is(err, errArchiveHeld) {
		return nil
	}
	return err
}

// NudgePendingArchive asks the deferrer to re-evaluate now. It is called from
// the chat-status hook on every status transition; sessionID is accepted for
// the call site's clarity and to skip the wake when nothing is pending there.
func (s *Server) NudgePendingArchive(sessionID string) {
	d := s.archiveDeferral()
	if sessionID != "" && !d.has(sessionID) {
		return
	}
	d.signal()
}

// CancelPendingArchive drops a pending archive for sessionID and clears its
// archiving flag. It reports whether one was pending.
func (s *Server) CancelPendingArchive(sessionID string) bool {
	return s.archiveDeferral().cancel(sessionID)
}

// RunArchiveDeferrer starts the deferrer loop on ctx and returns its done
// channel. Archives it fires are handed to track. main.go joins the loop as an
// archive producer, so it must stop before the archive drain closes.
func (s *Server) RunArchiveDeferrer(ctx context.Context, track session.ArchiveWorkerTracker) <-chan struct{} {
	d := s.archiveDeferral()
	return safego.Go(s.logger, func() { d.run(ctx, track) })
}
