// Package evidence keeps, per session, the verify evidence summary recorded on
// the session's current PR head, the open checklist items the verify park note
// recorded there, the proof page and confidence, and whether the operator's newest record on that head is a
// legacy send-back. All come from generic machine-readable lines
// (lib/bossalib/evidence) inside PR conversation comments, read in one pass,
// so bossd never depends on a repo-local marker. The one exception is a proof
// page this daemon uploaded itself (RecordPublishedPage), served for its head
// until the comments record a page there.
//
// Reads are cheap by construction: the display poller reports each session's
// PR on every poll until the PR ends, then reports the head the PR ended on
// once per poll cycle, and the reader reads a PR's comments
// only when a head is due — once when this process first sees the head (a
// fresh head, or any head after a bossd restart), at most once per refresh
// interval while the verify stage holds the head (parked or verifying) or has
// concluded on an open PR's head, once on the observation where verify lets go
// of the head, once on the first observation where verify has concluded on an
// open PR's head, once on the first observation where the PR has ended (merged
// or closed) whatever was read before, and once per refresh interval after a
// failed read until one succeeds. Verify posts its evidence before it
// concludes, and it can claim, conclude, re-run and merge a head between two
// polls, so no poll need see it hold the head: the concluded reads pick up a
// re-run on an open PR within one refresh interval, and the ended read is what
// guarantees the head the session ends on is read after verify finished. Any
// other head that has been read successfully is never read again.
//
// The throttle defers reads; it never drops one. An observation it skips that
// would be due when the refresh window ends owes a trailing read at that end,
// and one prompted by a PR comment webhook owes a read within
// commentReadDelay, since the comment it announces is new. A trailing read
// fires on its own timer, so a burst of comments whose last one carries the
// proof page is read within seconds even when no poll follows it.
//
// Because an ended PR is still observed every cycle, a failed ended read is
// retried by the same once-per-interval rule as any other failed read. Retain
// receives every session the poller still lists (all non-archived sessions)
// once per cycle. A merged or closed PR keeps the entry read for its head (the
// session timeline reads only this cache, so merging must not erase the
// evidence step) for as long as its session is listed, and only a new head
// replaces it. A session neither listed nor observed since the previous
// cycle — archived or deleted — keeps its proof record for the proof retention
// window after it first leaves the listing. A state with no proof record is
// dropped at that cycle. Listing or observing a session again resets its proof
// retention window.
package evidence

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/attention"
	"github.com/recurser/bossalib/kit/vcs"
)

// DefaultRefreshInterval bounds how often one head's comments are re-read.
const DefaultRefreshInterval = 5 * time.Minute

// DefaultReadTimeout bounds one evidence comment read. Observe runs inline in
// the display poller's serial loop, so an unbounded read (a stalled gh
// subprocess, a long paginated comment list) would stall every session's
// display status, not just this one's.
const DefaultReadTimeout = 30 * time.Second

// proofRetention is how long an unlisted, unobserved session keeps its proof
// record after its first missed cycle.
const proofRetention = 7 * 24 * time.Hour

// CommentFinder is the PR comment read the reader needs; vcs.Provider
// satisfies it.
type CommentFinder interface {
	FindPRCommentsWithMarker(ctx context.Context, repoPath string, prID int, marker string) ([]vcs.PRComment, error)
}

// Observation is one poll's view of a session's PR.
type Observation struct {
	SessionID string
	RepoPath  string
	PRNumber  int
	HeadSHA   string
	// IsPROpen is false for a merged or closed PR: verify is over for
	// HeadSHA, which is read once more and its entry kept.
	IsPROpen bool
	// IsVerifyActive is true while the verify stage holds the head: parked
	// for a human or verifying.
	IsVerifyActive bool
	// IsVerifyConcluded is true when verify has finished on HeadSHA (a
	// completed boss/verify status) and does not hold it. Verify posts its
	// evidence before it concludes, so this marks a head whose evidence is
	// final even when no poll saw verify hold it.
	IsVerifyConcluded bool
	// IsCommentEvent is true when a PR conversation comment's webhook
	// prompted the observation: a comment was just written, so the head is
	// read within commentReadDelay whatever the refresh throttle says.
	IsCommentEvent bool
}

// Entry is the evidence summary recorded on a session's current head.
type Entry struct {
	Summary Summary
	// RecordedAt is when the evidence comment was last written.
	RecordedAt time.Time
}

// Option configures a Reader.
type Option func(*Reader)

// WithClock injects the reader's clock (tests).
func WithClock(now func() time.Time) Option {
	return func(r *Reader) {
		if now != nil {
			r.now = now
		}
	}
}

// WithRefreshInterval overrides DefaultRefreshInterval; a non-positive value
// is ignored.
func WithRefreshInterval(d time.Duration) Option {
	return func(r *Reader) {
		if d > 0 {
			r.interval = d
		}
	}
}

// WithReadTimeout overrides DefaultReadTimeout; a non-positive value is
// ignored.
func WithReadTimeout(d time.Duration) Option {
	return func(r *Reader) {
		if d > 0 {
			r.readTimeout = d
		}
	}
}

// WithOnChange notifies consumers after the current summary changes or a new
// head invalidates it. The callback runs synchronously outside the reader lock,
// so it may read the cache and publish a newly hydrated session.
func WithOnChange(onChange func(context.Context, string)) Option {
	return func(r *Reader) { r.onChange = onChange }
}

// SetOnChange wires a consumer after its dependencies have been constructed.
func (r *Reader) SetOnChange(onChange func(context.Context, string)) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.onChange = onChange
	r.mu.Unlock()
}

// headState is what the reader knows about one session's current head.
type headState struct {
	head  string
	pr    int
	entry *Entry
	proof *ProofRecord
	// latest is the PR's newest non-legacy proof record, for this head or an
	// older one: the head's own record when it has one, else the newest
	// trusted record on any head. A new head on the same PR starts from the
	// previous head's latest until its first read answers.
	latest *ProofRecord
	// published is the proof page this daemon uploaded for head, merged into
	// proof and latest whenever the comments record no page for head.
	published string
	// openItems is what the park note recorded as keeping the head's PR
	// checklist open; nil when no note names this head.
	openItems []string
	parkAsks  []string
	// sentBack is true when the operator's newest record on the head is a
	// legacy send-back, which verify's merge refuses until an approval.
	sentBack  bool
	fetchedAt time.Time
	// failed is true when the last read of this head could not reach the
	// comments, so it is retried after the refresh interval.
	failed bool
	// verifyActive is the previous observation's IsVerifyActive, so the
	// observation where verify lets go of the head can be read once.
	verifyActive bool
	// concludedRead is true once a read was scheduled on an observation
	// where verify had concluded on the open PR's head. Verify claiming the
	// head again needs no reset: the observation where it lets go reads
	// anyway.
	concludedRead bool
	// endedRead is true once a read was scheduled on an observation of the
	// ended PR, kept apart from concludedRead because verify can re-run and
	// merge between two polls after a concluded read. An open observation
	// (a reopened PR) resets it.
	endedRead bool
	// seq numbers the reads scheduled for this head. Only the newest
	// scheduled read stores its result, so an older read that finishes last
	// cannot overwrite a newer one.
	seq uint64
	// trail is the read the throttle deferred, nil when none is owed.
	trail *trailingRead
	// cycle is the Reader's cycle count when the session was last observed,
	// so Retain keeps a session observed after the cycle listed sessions.
	cycle uint64
	// unlistedAt starts the proof retention window when neither listing nor
	// observation keeps this state live. Listing or observation clears it.
	unlistedAt time.Time
}

// due reports whether the head's comments should be read on an observation
// at now where verify holds the head (active), has finished with it on the
// open PR (concluded), or the PR has ended.
func (st *headState) due(now time.Time, interval time.Duration, active, concluded, ended bool) bool {
	if st.fetchedAt.IsZero() {
		return true
	}
	elapsed := now.Sub(st.fetchedAt) >= interval
	switch {
	case (active || concluded) && elapsed:
		return true
	case st.verifyActive && !active:
		return true
	case concluded && !st.concludedRead:
		return true
	case ended && !st.endedRead:
		return true
	case st.failed && elapsed:
		return true
	}
	return false
}

// Reader caches each session's current-head evidence summary. The zero value
// is not usable; construct with NewReader. A nil *Reader is a no-op.
type Reader struct {
	finder   CommentFinder
	logger   zerolog.Logger
	now      func() time.Time
	interval time.Duration
	// readTimeout bounds each comment read.
	readTimeout time.Duration
	onChange    func(context.Context, string)
	// rateLimitLog logs a comment read's quota refusal once per window.
	rateLimitLog vcs.RateLimitLog

	mu       sync.Mutex
	sessions map[string]*headState
	// cycle counts Retain calls.
	cycle uint64
}

// NewReader returns a Reader that reads comments through finder. A nil finder
// yields a reader that never reads and never has a summary.
func NewReader(finder CommentFinder, logger zerolog.Logger, opts ...Option) *Reader {
	r := &Reader{
		finder:      finder,
		logger:      logger,
		now:         time.Now,
		interval:    DefaultRefreshInterval,
		readTimeout: DefaultReadTimeout,
		sessions:    make(map[string]*headState),
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// Observe records one poll of a session's PR and, when the head is due (see
// the package doc), re-reads the evidence comment. A summary whose head is not
// obs.HeadSHA is ignored; a new head drops the old head's summary at once. A
// failed read is logged and waits out the interval before it is retried, so a
// broken read cannot turn into a read per poll. An observation with no head
// changes nothing but counts as observing the session for Retain.
func (r *Reader) Observe(ctx context.Context, obs Observation) {
	if r == nil || obs.SessionID == "" {
		return
	}
	head := strings.TrimSpace(obs.HeadSHA)
	// Verify cannot hold an ended PR's head, and while it holds a head it has
	// not concluded there.
	ended := !obs.IsPROpen
	active := !ended && obs.IsVerifyActive
	concluded := !ended && !active && obs.IsVerifyConcluded

	r.mu.Lock()
	now := r.now()
	st := r.sessions[obs.SessionID]
	if head == "" || r.finder == nil {
		if st != nil {
			st.cycle = r.cycle
			st.unlistedAt = time.Time{}
		}
		r.mu.Unlock()
		return
	}
	// Comments belong to one PR, so a session moved to another PR starts over
	// even at the same head; only a new head on the same PR keeps latest.
	samePR := st != nil && st.pr == obs.PRNumber
	replaced := !samePR || !sameHead(st.head, head)
	invalidated := st != nil && replaced && (st.entry != nil || st.proof != nil || len(st.parkAsks) > 0 || !samePR && st.latest != nil)
	if replaced {
		st.stopTrail()
		next := &headState{head: head, pr: obs.PRNumber}
		if samePR {
			next.latest = st.latest
		}
		st = next
		r.sessions[obs.SessionID] = st
	}
	st.cycle = r.cycle
	st.unlistedAt = time.Time{}
	due := st.due(now, r.interval, active, concluded, ended)
	if !due {
		r.trail(ctx, st, obs, now, st.trailAt(now, r.interval, active, concluded, ended, obs.IsCommentEvent))
	}
	st.verifyActive = active
	if !ended {
		st.endedRead = false
	}
	var seq uint64
	if due {
		seq = st.schedule(now)
		if concluded {
			st.concludedRead = true
		}
		if ended {
			st.endedRead = true
		}
	}
	onChange := r.onChange
	r.mu.Unlock()
	if invalidated && onChange != nil {
		onChange(ctx, obs.SessionID)
	}
	if !due {
		return
	}

	found, err := r.read(ctx, obs, head)
	r.store(ctx, obs.SessionID, st, seq, found, err)
}

// headComments is what one read of a head's comments found.
type headComments struct {
	entry     *Entry
	proof     *ProofRecord
	latest    *ProofRecord
	openItems []string
	parkAsks  []string
	sentBack  bool
}

func (found *headComments) readParkNote(body, head string) {
	if items, ok := ParseOpenItems(body); found.openItems == nil && ok && sameHead(items.Head, head) {
		found.openItems = items.Items
	}
	if asks, ok := ParseParkAsks(body); found.parkAsks == nil && ok && sameHead(asks.Head, head) {
		found.parkAsks = asks.Asks
	}
}

// schedule marks a read of st's head as started at now and returns its
// sequence number. r.mu must be held.
func (st *headState) schedule(now time.Time) uint64 {
	st.fetchedAt = now
	st.seq++
	return st.seq
}

// store records the result of the read numbered seq for st. It stores only
// from the newest read scheduled for the state the read was for: a concurrent
// Observe for a newer head has replaced the state and must not get this
// entry, and the scheduled poll and a webhook refresh can each have a read
// of one head in flight, where an older read finishing last would
// overwrite the newer result, for good on a head that is not read again. A
// failed read says nothing about the comments, so it keeps the head's
// known-good entry, open items and send-back; a successful read that finds no
// usable comment clears them.
func (r *Reader) store(ctx context.Context, sessionID string, st *headState, seq uint64, found headComments, err error) {
	r.mu.Lock()
	cur := r.sessions[sessionID]
	if cur != st || cur.seq != seq {
		r.mu.Unlock()
		return
	}
	cur.failed = err != nil
	changed := false
	if err == nil {
		found.proof, found.latest = cur.withPublished(found.proof, found.latest)
		entry := found.entry
		changed = (cur.entry == nil) != (entry == nil)
		if cur.entry != nil && entry != nil {
			changed = cur.entry.Summary != entry.Summary || !cur.entry.RecordedAt.Equal(entry.RecordedAt)
		}
		changed = changed || !cur.proof.equal(found.proof) || !cur.latest.equal(found.latest) || !slices.Equal(cur.openItems, found.openItems) || !slices.Equal(cur.parkAsks, found.parkAsks) || cur.sentBack != found.sentBack
		cur.proof = found.proof
		cur.latest = found.latest
		cur.entry = entry
		cur.openItems = found.openItems
		cur.parkAsks = found.parkAsks
		cur.sentBack = found.sentBack
	}
	onChange := r.onChange
	r.mu.Unlock()
	if changed && onChange != nil {
		onChange(ctx, sessionID)
	}
}

// Retain keeps listed sessions and those observed since the previous cycle.
// The display poller calls it once per cycle with all non-archived sessions,
// regardless of PR state. Unlisted, unobserved states with proof survive for
// proofRetention from their first missed cycle; states without proof are
// dropped immediately. Listing or observing a session resets the window.
// Sparing a session observed since the previous cycle protects one created
// after that cycle listed sessions. A read in flight for a dropped state
// finds it gone and stores nothing.
func (r *Reader) Retain(live map[string]struct{}) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	for id, st := range r.sessions {
		if _, ok := live[id]; ok || st.cycle == r.cycle {
			st.unlistedAt = time.Time{}
			continue
		}
		if st.proof == nil {
			st.stopTrail()
			delete(r.sessions, id)
			continue
		}
		if st.unlistedAt.IsZero() {
			st.unlistedAt = now
		}
		if now.Sub(st.unlistedAt) >= proofRetention {
			st.stopTrail()
			delete(r.sessions, id)
		}
	}
	r.cycle++
}

// read fetches the comments carrying a machine-readable boss line and returns
// the newest usable evidence summary (nil when none is usable for head), the
// newest usable open-items list, and whether the newest operator record on
// head is a send-back. Evidence and open items are dated by when their body
// was last written, since verify edits them in place; an operator record is
// dated by when it was posted, the comment id breaking a tie, as verify's
// operatorDecision dates it. A non-nil error means the comments could not be
// read at all, which is not evidence that none is usable. A comment is usable only
// when a trusted author wrote it (vcs.IsTrustedReviewAuthor: anyone can
// comment on a public PR and copy the marker) and its line parses for head; an
// unusable newer comment never hides an older usable one. An operator record
// counts, as verify counts it, only from an owner, member or collaborator, and
// an approval only when it waives known codes. Verify also requires write
// access, which a comment does not carry, so bossd may honour a send-back
// verify ignores, and the row then stays in progress. A record without a
// posting time cannot be ordered against the others, so it reads as a
// send-back: the row stays in progress rather than offering a merge verify may
// refuse.
func (r *Reader) read(ctx context.Context, obs Observation, head string) (headComments, error) {
	ctx, cancel := context.WithTimeout(ctx, r.readTimeout)
	defer cancel()
	comments, err := r.finder.FindPRCommentsWithMarker(ctx, obs.RepoPath, obs.PRNumber, CommentMarker)
	if err != nil {
		r.logger.WithLevel(r.rateLimitLog.Level("read PR comments", err)).Err(err).
			Str("session_id", obs.SessionID).
			Int("pr_number", obs.PRNumber).
			Msg("evidence reader: read PR comments failed; retrying after the refresh interval")
		return headComments{}, err
	}
	var (
		found     headComments
		decider   *vcs.PRComment
		unordered bool
		proof     *ProofLine
		proofAt   time.Time
		latest    *ProofLine
		latestAt  time.Time
		// The newest page problem noted for each head, by lower-case head.
		problems = map[string]PageProblem{}
	)
	for i := range comments {
		c := &comments[i]
		if !vcs.IsTrustedReviewAuthor(c.AuthorLogin, c.AuthorAssociation) {
			if strings.Contains(c.Body, ProofMarker) {
				r.logger.Debug().
					Str("session_id", obs.SessionID).
					Int("pr_number", obs.PRNumber).
					Int64("comment_id", c.ID).
					Str("author", c.AuthorLogin).
					Str("author_association", c.AuthorAssociation).
					Msg("evidence reader: dropped proof comment from untrusted author")
			}
			continue
		}
		if summary, ok := Parse(c.Body); found.entry == nil && ok && sameHead(summary.Head, head) {
			found.entry = &Entry{Summary: summary, RecordedAt: c.WrittenAt}
		}
		if line, ok := ParseProof(c.Body); ok {
			line.Summary = proofNoteSummary(c.Body)
			if proof == nil && sameHead(line.Head, head) {
				proof, proofAt = &line, c.WrittenAt
			}
			if latest == nil {
				latest, latestAt = &line, c.WrittenAt
			}
		}
		notePageProblem(problems, c.Body)
		found.readParkNote(c.Body, head)
		rec, ok := ParseOperatorRecord(c.Body)
		if !ok || !sameHead(rec.Head, head) || !vcs.IsTrustedAuthorAssociation(c.AuthorAssociation) ||
			slices.ContainsFunc(rec.Waives, unknownParkCode) {
			continue
		}
		unordered = unordered || c.CreatedAt.IsZero()
		if decider == nil || postedAfter(c, decider) {
			found.sentBack, decider = rec.IsSendBack, c
		}
	}
	found.proof = withPageProblem(buildRecord(proof, proofAt, found.entry), problems)
	found.latest = withPageProblem(buildRecord(latest, latestAt, nil), problems)
	if proof != nil {
		found.latest = found.proof
	}
	found.sentBack = found.sentBack || unordered
	return found, nil
}

// withPageProblem attaches the page problem noted for a page-less record's head.
func withPageProblem(record *ProofRecord, problems map[string]PageProblem) *ProofRecord {
	if record != nil && record.Page == "" && !record.Legacy {
		record.PageProblem = problems[strings.ToLower(record.Head)]
	}
	return record
}

// postedAfter reports whether a was posted after b, the larger comment id
// breaking a tie.
func postedAfter(a, b *vcs.PRComment) bool {
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.After(b.CreatedAt)
	}
	return a.ID > b.ID
}

// unknownParkCode reports a code outside verify's closed park-code vocabulary;
// verify ignores an approval that waives one.
func unknownParkCode(code string) bool {
	return !attention.IsReportedParkCode(code)
}

// SentBack reports whether the operator's newest record on head, when head is
// the session's current head, is a legacy send-back.
func (r *Reader) SentBack(sessionID, head string) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.sessions[sessionID]
	return st != nil && sameHead(st.head, head) && st.sentBack
}

// Get returns the evidence summary recorded on the session's current head.
func (r *Reader) Get(sessionID string) (Summary, bool) {
	entry, ok := r.Entry(sessionID)
	return entry.Summary, ok
}

// Entry returns the summary and its recording time for the session's current
// head.
func (r *Reader) Entry(sessionID string) (Entry, bool) {
	if r == nil {
		return Entry{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.sessions[sessionID]
	if st == nil || st.entry == nil {
		return Entry{}, false
	}
	return *st.entry, true
}

// OpenItems returns what the verify park note recorded as keeping the PR
// checklist open on head, when head is the session's current head.
func (r *Reader) OpenItems(sessionID, head string) []string {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.sessions[sessionID]
	if st == nil || !sameHead(st.head, head) {
		return nil
	}
	return slices.Clone(st.openItems)
}

// ParkAsks returns full ordered ask names only for the session's current head.
func (r *Reader) ParkAsks(sessionID, head string) []string {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.sessions[sessionID]
	if st == nil || !sameHead(st.head, head) {
		return nil
	}
	return slices.Clone(st.parkAsks)
}

// sameHead compares two commit SHAs case-insensitively.
func sameHead(a, b string) bool {
	return a != "" && strings.EqualFold(a, b)
}

// Proof returns the proof record for head only when it is the session's current
// head. Its slices are copied so consumers cannot mutate the cache.
func (r *Reader) Proof(sessionID, head string) (ProofRecord, bool) {
	if r == nil {
		return ProofRecord{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.sessions[sessionID]
	if st == nil || st.proof == nil || !sameHead(st.head, head) {
		return ProofRecord{}, false
	}
	return st.proof.clone(), true
}

// LatestProof returns the newest non-legacy proof record on the session's PR,
// which can be for an older head than the current one (headState.latest). Its
// slices are copied so consumers cannot mutate the cache.
func (r *Reader) LatestProof(sessionID string) (ProofRecord, bool) {
	if r == nil {
		return ProofRecord{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.sessions[sessionID]
	if st == nil || st.latest == nil {
		return ProofRecord{}, false
	}
	return st.latest.clone(), true
}
