package session

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossalib/sessionreason"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/evidence"
	"github.com/recurser/bossd/internal/ghusage"
	"github.com/recurser/bossd/internal/status"
)

const (
	webhookHealthyWindow   = 5 * time.Minute
	webhookHealthyInterval = 5 * time.Minute
)

// DisplayPoller periodically polls PR status, checks, and reviews for all
// active sessions with PRs and updates the DisplayTracker with computed display statuses.
type DisplayPoller struct {
	sessions           db.SessionStore
	repos              db.RepoStore
	provider           vcs.Provider
	tracker            *status.DisplayTracker
	snapshots          db.CheckSnapshotStore // optional; nil disables persistence
	completionNotifier CompletionNotifier
	health             DisplayWebhookHealth   // optional; nil polls every repo at interval
	archiver           Archiver               // optional; nil disables archive-after-merge
	archiveTracker     ArchiveWorkerTracker   // optional; nil leaves archives outside shutdown coordination
	receiptPoster      vcs.CommitStatusPoster // optional; nil (or nil receiptProbe) disables receipt carrying
	receiptProbe       ReceiptPushProbe       // optional; see SetReceiptCarrier
	evidence           EvidenceObserver       // optional; nil disables evidence reads
	required           RequiredChecksSource   // optional; nil requires no named checks
	stacks             StackRefresher         // optional; nil detects no stacked PRs
	interval           time.Duration
	logger             zerolog.Logger
	rateLimitLog       vcs.RateLimitLog // logs each read site's quota refusal once per window
	done               chan struct{}

	refreshMu sync.Mutex
	// latestWebhookRefresh maps session ID -> the last time a webhook refreshed
	// that session. A session only backs off its poll interval when it received
	// a webhook recently; sibling sessions in the same repo are unaffected.
	latestWebhookRefresh map[string]time.Time
	lastPollMu           sync.Mutex
	lastPoll             map[string]time.Time
	// observed is this poller's own last read of each session's PR, guarded by
	// lastPollMu. Other tracker writers never touch it, so a difference between
	// two reads is a change on GitHub, not another writer's update.
	observed map[string]prObservation
	// baseMoved maps session ID -> when a push to its PR's base branch was
	// noted (NoteBaseMoved), guarded by lastPollMu. See baseMovePending.
	baseMoved map[string]time.Time
}

// prObservation is one GitHub read of a session's PR, reduced to the changes
// GitHub always announces with a pull_request webhook.
type prObservation struct {
	prNumber   int
	headSHA    string
	baseBranch string
	ended      bool
	at         time.Time
}

// announcedBy reports whether going from o to next is a change GitHub sends a
// pull_request webhook for: a new head (synchronize) or the PR ending (closed).
func (o prObservation) announcedBy(next prObservation) bool {
	if o.prNumber != next.prNumber {
		return false
	}
	newHead := o.headSHA != "" && next.headSHA != "" && o.headSHA != next.headSHA
	return newHead || (!o.ended && next.ended)
}

// NewDisplayPoller creates a new display status poller.
func NewDisplayPoller(
	sessions db.SessionStore,
	repos db.RepoStore,
	provider vcs.Provider,
	tracker *status.DisplayTracker,
	interval time.Duration,
	logger zerolog.Logger,
) *DisplayPoller {
	return &DisplayPoller{
		sessions: sessions,
		repos:    repos,
		provider: provider,
		tracker:  tracker,
		interval: interval,
		logger:   logger,
		done:     make(chan struct{}),
	}
}

// SetSnapshotStore wires an optional CheckSnapshotStore. When set, every
// successful pollSession persists what the daemon saw + the DisplayStatus
// it computed, so `boss session checks <id>` can show the timeline.
// nil-safe — leaving the store unset disables persistence (handy for
// tests that don't want SQLite writes on every tick).
func (p *DisplayPoller) SetSnapshotStore(s db.CheckSnapshotStore) {
	p.snapshots = s
}

// EvidenceObserver receives each poll's view of a session's PR so the verify
// evidence summary for the current head can be kept (*evidence.Reader).
type EvidenceObserver interface {
	Observe(ctx context.Context, obs evidence.Observation)
	// Retain is called once per poll cycle with every session the cycle
	// listed, so state for archived and deleted sessions can be dropped.
	Retain(live map[string]struct{})
}

// SetEvidenceObserver wires the verify evidence reader. nil-safe: leaving it
// unset reads no evidence.
func (p *DisplayPoller) SetEvidenceObserver(o EvidenceObserver) {
	p.evidence = o
}

// observeEvidence reports one poll to the evidence observer. The verify stage
// holds the head only while the display status is NeedsHuman or Verifying, and
// has finished with it once a completed boss/verify status is on it; the
// observer uses both to decide when the head's evidence is worth re-reading.
// checks is nil where the poll read none (a draft PR); an ended PR is
// reported by settleEndedPR.
func (p *DisplayPoller) observeEvidence(ctx context.Context, sessionID, repoPath string, prNumber int, prStatus *vcs.PRStatus, checks []vcs.CheckResult, info vcs.DisplayInfo) {
	if p.evidence == nil || prStatus == nil {
		return
	}
	p.evidence.Observe(ctx, evidence.Observation{
		SessionID:         sessionID,
		RepoPath:          repoPath,
		PRNumber:          prNumber,
		HeadSHA:           prStatus.HeadSHA,
		IsPROpen:          prStatus.State == vcs.PRStateOpen,
		IsVerifyActive:    info.Status == vcs.DisplayStatusNeedsHuman || info.Status == vcs.DisplayStatusVerifying,
		IsVerifyConcluded: hasConcludedVerify(checks),
	})
}

// hasConcludedVerify reports whether checks carry a completed boss/verify
// status without a hold: the verify stage finished on the head (passed or failed).
func hasConcludedVerify(checks []vcs.CheckResult) bool {
	for _, c := range checks {
		if c.Name == vcs.VerifyStatusContext && c.Status == vcs.CheckStatusCompleted && !vcs.IsVerifyHold(c) {
			return true
		}
	}
	return false
}

// ReceiptPushProbe is the git evidence receipt carrying needs: whether a
// session's own worktree pushed newSHA on top of fromSHA (SessionPushedHead),
// and whether two commits carry identical content (SameTree). *git.Manager
// satisfies it; it is declared here so the poller needs no dependency on the
// large worktree interface.
type ReceiptPushProbe interface {
	SessionPushedHead(ctx context.Context, worktreePath, branch, fromSHA, newSHA string) (bool, error)
	SameTree(ctx context.Context, worktreePath, a, b string) (bool, error)
}

// SetReceiptCarrier wires boss/build receipt carrying (BOS-1452): when a
// session's own worktree pushes a head descending from the last receipted
// head with the same tree (no content change, e.g. an empty commit), the
// poller posts a carried receipt on the new head so the hand-off status
// survives it. A head that changed content is never carried; it stays
// unreceipted and verify parks it as no-receipt for a human (see
// maybeCarryReceipt). nil-safe: either argument nil disables carrying.
func (p *DisplayPoller) SetReceiptCarrier(poster vcs.CommitStatusPoster, probe ReceiptPushProbe) {
	p.receiptPoster = poster
	p.receiptProbe = probe
}

// SetWebhookHealth wires the webhook-delivery tracker. Sessions in a repo whose
// webhooks reach the daemon are polled at webhookSafetyNetInterval instead of
// interval, and every PR change a read finds is reported to it as a candidate
// missed webhook. nil-safe: leaving it unset polls every repo at interval,
// and parked sessions at parkedInterval's fallback.
func (p *DisplayPoller) SetWebhookHealth(h DisplayWebhookHealth) {
	p.health = h
}

// SetCompletionNotifier wires the task-orchestrator completion hook for
// terminal-state reconciles recovered by the display poller.
func (p *DisplayPoller) SetCompletionNotifier(n CompletionNotifier) {
	p.completionNotifier = n
}

// SetArchiver wires the archive-after-merge automation onto the poller's
// terminal reconcile, so a session this poller lands on Merged is archived when
// its repo has ShouldArchiveSessionsAfterMerge on — the same hook the PR-merged
// webhook runs (BOS-697). Before this, the reconcile was the *only* path to
// Merged for a daemon that missed the webhook, and it never archived.
// nil-safe: leaving it unset disables the automation.
//
// track joins the archive goroutine this path launches to daemon shutdown
// (BOS-923); nil leaves it untracked. It is a parameter of this setter, not a
// separate method, so an archiver cannot be wired without a tracker decision at
// the same call site.
func (p *DisplayPoller) SetArchiver(a Archiver, track ArchiveWorkerTracker) {
	p.archiver = a
	p.archiveTracker = track
}

// HasArchiveTracker reports whether an archive worker tracker is wired, for the
// startup wiring assertion. See Dispatcher.HasArchiveTracker.
func (p *DisplayPoller) HasArchiveTracker() bool { return p.archiveTracker != nil }

func (p *DisplayPoller) notifyCompletion(ctx context.Context, sessionID string, outcome domain.TaskMappingStatus) {
	if p.completionNotifier != nil {
		p.completionNotifier.HandleSessionCompleted(ctx, sessionID, outcome)
	}
}

// Run restores each session's last persisted status, then starts the polling
// loop in a background goroutine. It stops when the context is cancelled.
func (p *DisplayPoller) Run(ctx context.Context) {
	p.restore(ctx)
	safego.Go(p.logger, func() {
		defer close(p.done)

		ticker := time.NewTicker(p.interval)
		defer ticker.Stop()

		// Poll immediately on start for initial state.
		p.poll(ctx)

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				p.poll(ctx)
			}
		}
	})
}

// Done returns a channel closed when Run's goroutine exits.
func (p *DisplayPoller) Done() <-chan struct{} { return p.done }

func (p *DisplayPoller) recordRefresh(sessionID string, ts time.Time) {
	p.refreshMu.Lock()
	defer p.refreshMu.Unlock()
	if p.latestWebhookRefresh == nil {
		p.latestWebhookRefresh = make(map[string]time.Time)
	}
	if prev, ok := p.latestWebhookRefresh[sessionID]; !ok || ts.After(prev) {
		p.latestWebhookRefresh[sessionID] = ts
	}
}

// intervalFor is the poll interval for one session. A session whose PR's base
// branch just moved keeps the configured interval until GitHub answers its
// mergeability, and a parked one backs off as parkedInterval says (a base-move
// conflict arrives only as a branch push). For other sessions, webhook evidence only ever
// LENGTHENS it: a session a webhook refreshed recently backs off to at least
// webhookHealthyInterval, and a session in a repo whose webhooks reach the
// daemon backs off to at least webhookSafetyNetInterval. Both take the max with
// the configured interval, so a deliberately long DisplayPollInterval is never
// shortened by good news.
func (p *DisplayPoller) intervalFor(repoOriginURL, sessionID string, now time.Time) time.Duration {
	if p.baseMovePending(sessionID, now) {
		return p.interval
	}
	if entry := p.tracker.Get(sessionID); entry != nil && entry.Status == vcs.DisplayStatusNeedsHuman {
		return p.parkedInterval(repoOriginURL)
	}
	interval := p.interval
	p.refreshMu.Lock()
	last, ok := p.latestWebhookRefresh[sessionID]
	if ok && now.Sub(last) > webhookHealthyWindow {
		delete(p.latestWebhookRefresh, sessionID)
		ok = false
	}
	p.refreshMu.Unlock()
	if ok && now.Sub(last) <= webhookHealthyWindow {
		interval = max(interval, webhookHealthyInterval)
	}
	if p.health != nil && p.health.WebhookDeliveryHealthy(repoOriginURL) {
		interval = max(interval, webhookSafetyNetInterval)
	}
	return interval
}

func (p *DisplayPoller) markPolled(sessionID string, ts time.Time) {
	p.lastPollMu.Lock()
	defer p.lastPollMu.Unlock()
	if p.lastPoll == nil {
		p.lastPoll = make(map[string]time.Time)
	}
	p.lastPoll[sessionID] = ts
}

func (p *DisplayPoller) shouldPollSession(repoOriginURL, sessionID string, now time.Time) bool {
	interval := p.intervalFor(repoOriginURL, sessionID, now)

	p.lastPollMu.Lock()
	defer p.lastPollMu.Unlock()
	if last, ok := p.lastPoll[sessionID]; ok && now.Sub(last) < interval {
		return false
	}
	if p.lastPoll == nil {
		p.lastPoll = make(map[string]time.Time)
	}
	p.lastPoll[sessionID] = now
	return true
}

func (p *DisplayPoller) pruneWebhookRefreshes(now time.Time) {
	p.refreshMu.Lock()
	defer p.refreshMu.Unlock()
	for sessionID, last := range p.latestWebhookRefresh {
		if now.Sub(last) > webhookHealthyWindow {
			delete(p.latestWebhookRefresh, sessionID)
		}
	}
}

func (p *DisplayPoller) pruneLastPoll(active map[string]struct{}) {
	p.lastPollMu.Lock()
	defer p.lastPollMu.Unlock()
	for sessionID := range p.lastPoll {
		if _, ok := active[sessionID]; !ok {
			delete(p.lastPoll, sessionID)
		}
	}
	for sessionID := range p.observed {
		if _, ok := active[sessionID]; !ok {
			delete(p.observed, sessionID)
		}
	}
	for sessionID := range p.baseMoved {
		if _, ok := active[sessionID]; !ok {
			delete(p.baseMoved, sessionID)
		}
	}
}

// observePR records this read of a session's PR. When the poller read the same
// PR before and it has since changed in a way a webhook announces, it reports
// the change to the webhook tracker, which decides whether a webhook was missed.
// A read that knows the PR's mergeability (or finds it ended) settles a pending
// base move.
func (p *DisplayPoller) observePR(repoOriginURL, sessionID string, prNumber int, pr *vcs.PRStatus) {
	next := prObservation{
		prNumber:   prNumber,
		headSHA:    pr.HeadSHA,
		baseBranch: pr.BaseBranch,
		ended:      pr.State == vcs.PRStateMerged || pr.State == vcs.PRStateClosed,
		at:         time.Now(),
	}
	p.lastPollMu.Lock()
	if p.observed == nil {
		p.observed = make(map[string]prObservation)
	}
	prev, seen := p.observed[sessionID]
	p.observed[sessionID] = next
	if pr.Mergeable != nil || next.ended {
		delete(p.baseMoved, sessionID)
	}
	p.lastPollMu.Unlock()
	if seen && p.health != nil && prev.announcedBy(next) {
		p.health.NotePolledChange(repoOriginURL, prev.at)
	}
}

// RefreshPR re-polls one PR's display status on demand and credits the affected
// sessions with webhook health, backing their scheduled poll interval off to
// webhookHealthyInterval. Use it only for refreshes actually triggered by an
// inbound webhook — the backoff is only sound as evidence that the webhook
// pipeline is delivering for that session. Locally-initiated refreshes must use
// RefreshPRWithoutWebhookCredit.
//
// Its GitHub calls are metered as the display poller's; the uncredited variant
// keeps its caller's label, since the caller acted on the PR.
func (p *DisplayPoller) RefreshPR(ctx context.Context, repoOriginURL string, prNumber int) error {
	return p.refreshPR(ghusage.WithLabel(ctx, ghusage.LabelDisplayPoller), repoOriginURL, prNumber, true)
}

// RefreshPRWithoutWebhookCredit re-polls one PR's display status on demand
// without treating the refresh as evidence of webhook health. Callers that
// refresh because the daemon itself just acted on the PR (MergeSession) have no
// webhook to credit: crediting one would stretch the session's scheduled poll
// interval to webhookHealthyInterval, so at any DisplayPollInterval below that
// (including the 2-minute default) a still-active session's status would
// refresh LESS often after a blocked or failed merge than before it — the
// caller's cadence should not hinge on who last refreshed. The immediate-poll
// suppression (markPolled) still applies to both variants — that part is just
// "this session was polled a moment ago".
func (p *DisplayPoller) RefreshPRWithoutWebhookCredit(ctx context.Context, repoOriginURL string, prNumber int) error {
	return p.refreshPR(ctx, repoOriginURL, prNumber, false)
}

func (p *DisplayPoller) refreshPR(ctx context.Context, repoOriginURL string, prNumber int, creditWebhookHealth bool) error {
	now := time.Now()
	repo, err := p.repos.GetByOriginURL(ctx, repoOriginURL)
	if err != nil {
		return fmt.Errorf("display poller: get repo by origin %q: %w", repoOriginURL, err)
	}

	sessions, err := p.sessions.ListActive(ctx, repo.ID)
	if err != nil {
		return fmt.Errorf("display poller: list active sessions for repo %q: %w", repo.ID, err)
	}

	refreshed := 0
	refreshedSessions := make([]string, 0, len(sessions))
	for _, sess := range sessions {
		if sess.PRNumber == nil || *sess.PRNumber != prNumber {
			continue
		}
		// A head-less end (the PR-merged/closed webhook's) is read now, so
		// the end reaches the snapshot history and the evidence reader without
		// waiting for the session's scheduled poll.
		if isSettledEnd(p.tracker.Get(sess.ID)) {
			continue
		}
		if p.pollSession(ctx, repo, sess, *sess.PRNumber) {
			refreshed++
			refreshedSessions = append(refreshedSessions, sess.ID)
		}
	}
	if refreshed > 0 {
		for _, sessionID := range refreshedSessions {
			p.markPolled(sessionID, now)
			if creditWebhookHealth {
				p.recordRefresh(sessionID, now)
			}
		}
	}

	p.logger.Info().
		Str("repo_origin_url", repoOriginURL).
		Int("pr_number", prNumber).
		Strs("session_ids", refreshedSessions).
		Int("sessions_refreshed", refreshed).
		Msg("display poller: refresh pr")
	return nil
}

// poll iterates all active sessions with PRs and updates display statuses.
//
// The scheduled sweep reads through the provider's short read cache
// (vcs.WithCachedReads), so it shares one GitHub read per PR with the
// state-machine poller. RefreshPR does not: it runs after a webhook or the
// daemon's own action on the PR, when only a fresh read is useful.
func (p *DisplayPoller) poll(ctx context.Context) {
	ctx = ghusage.WithLabel(vcs.WithCachedReads(ctx), ghusage.LabelDisplayPoller)
	now := time.Now()
	p.pruneWebhookRefreshes(now)
	activeSessions := make(map[string]struct{})
	// listed is every non-archived session, terminal PRs included, for the
	// evidence observer; it is only complete when every listing succeeded.
	listed := make(map[string]struct{})
	listedAll := true
	repos, err := p.repos.List(ctx)
	if err != nil {
		p.logger.Error().Err(err).Msg("display poller: list repos")
		return
	}

	for _, repo := range repos {
		sessions, err := p.sessions.ListActive(ctx, repo.ID)
		if err != nil {
			p.logger.Error().Err(err).Str("repo", repo.ID).Msg("display poller: list sessions")
			listedAll = false
			continue
		}

		for _, sess := range sessions {
			listed[sess.ID] = struct{}{}
			if sess.PRNumber == nil {
				continue
			}
			// Skip a terminal PR whose end carries its head — no further
			// polling needed — but settle the end into the snapshot history and
			// the evidence reader, which RefreshSessionPR skipped. The
			// PR-merged/closed webhook's entry carries no head: that session
			// takes the throttled poll below, which records the end on the head
			// the PR ended on, or, if the PR was reopened, polls it open again.
			if entry := p.tracker.Get(sess.ID); isSettledEnd(entry) {
				p.settleEndedPR(ctx, repo.OriginURL, sess.ID, *sess.PRNumber, entry)
				continue
			}
			activeSessions[sess.ID] = struct{}{}
			if !p.shouldPollSession(repo.OriginURL, sess.ID, now) {
				continue
			}
			p.pollSession(ctx, repo, sess, *sess.PRNumber)
		}
		if p.stacks != nil {
			p.stacks.Refresh(ctx, repo, sessions)
		}
	}
	p.pruneLastPoll(activeSessions)
	// A partial listing would drop the sessions it missed, blanking their
	// evidence until a later cycle observes and re-reads them.
	if p.evidence != nil && listedAll {
		p.evidence.Retain(listed)
	}
}

// pollSession fetches PR status, checks, and reviews for a single session
// and updates the tracker with the computed display status.
func (p *DisplayPoller) pollSession(ctx context.Context, repo *models.Repo, sess *models.Session, prNumber int) bool {
	sessionID := sess.ID
	repoPath := repo.OriginURL
	prStatus, err := p.provider.GetPRStatus(ctx, repoPath, prNumber)
	if err != nil {
		p.logger.WithLevel(p.rateLimitLog.Level("display poller: get PR status", err)).Err(err).Str("session", sessionID).Msg("display poller: get PR status")
		return false
	}
	p.observePR(repoPath, sessionID, prNumber, prStatus)

	p.logger.Info().
		Str("session_id", sessionID).
		Str("repo_origin_url", repoPath).
		Int("pr_number", prNumber).
		Str("pr_state", prStateString(prStatus.State)).
		Bool("pr_draft", prStatus.Draft).
		Msg("display poller: fetched PR status")

	if prStatus.State == vcs.PRStateMerged || prStatus.State == vcs.PRStateClosed {
		// Reconcile persisted lifecycle state before recording the terminal
		// tracker entry. Once the entry is terminal, poll() and RefreshPR() skip
		// the session, so a transient store error inside the reconcile would
		// otherwise never retry until a daemon restart.
		if err := p.reconcileTerminalPRForSession(ctx, sessionID, prStatus); err != nil {
			p.logger.Warn().Err(err).Str("session", sessionID).Msg("display poller: terminal-PR reconcile failed; will retry next poll")
			return false
		}
		info := vcs.ComputeDisplayStatus(prStatus, nil, nil)
		info.HeadSHA = prStatus.HeadSHA
		info.AddedLineCount = prStatus.AddedLineCount
		info.DeletedLineCount = prStatus.DeletedLineCount
		info.ChangedFileCount = prStatus.ChangedFileCount
		// The end is dated when the daemon learned of it: by the webhook's
		// entry when one already marked the PR so, otherwise by this poll.
		end := &status.DisplayEntry{Status: info.Status, HeadSHA: info.HeadSHA, UpdatedAt: time.Now()}
		if prev := p.tracker.Get(sessionID); prev != nil && prev.Status == info.Status {
			end.UpdatedAt = prev.UpdatedAt
		}
		p.tracker.Set(sessionID, info)
		p.settleEndedPR(ctx, repoPath, sessionID, prNumber, end)
		return true
	}

	// Drafts held by bossd remain repairable; reviews stay skipped until ready.
	if prStatus.Draft {
		checkSet, err := vcs.ReadCheckSetRequiring(ctx, p.provider, repoPath, prNumber, prStatus.HeadSHA, requiredChecksPolicy(ctx, p.required, repo.LocalPath).For(prStatus.BaseBranch), vcs.CheckReadLog{
			Logger:       &p.logger,
			RateLimitLog: &p.rateLimitLog,
			Site:         "display poller",
		})
		if err != nil {
			p.logger.WithLevel(p.rateLimitLog.Level("display poller: get draft check results", err)).Err(err).Str("session", sessionID).Msg("display poller: get draft check results; preserving previous status")
			return false
		}
		checks := checkSet.Checks
		info := vcs.ComputeDisplayStatusWith(prStatus, checks, nil, vcs.DisplayOptions{DraftHeldByBossd: sess.State.HoldsBossdDraft()})
		info.Mergeable = prStatus.Mergeable
		info.AddedLineCount = prStatus.AddedLineCount
		info.DeletedLineCount = prStatus.DeletedLineCount
		info.ChangedFileCount = prStatus.ChangedFileCount
		info.HeadSHA = prStatus.HeadSHA
		info.IsPartial = vcs.IsPartialMarked(prStatus.Title, prStatus.Body)
		p.persistSnapshot(ctx, sessionID, prStatus, checks, info)
		p.latchCheckState(ctx, sess, prStatus.HeadSHA, checks, requiredChecksPolicy(ctx, p.required, repo.LocalPath).For(prStatus.BaseBranch))
		p.tracker.Set(sessionID, info)
		p.observeEvidence(ctx, sessionID, repoPath, prNumber, prStatus, checks, info)
		return true
	}

	// On any inputs error, skip the update rather than recomputing with empty
	// results. A transient GitHub API blip would otherwise collapse a
	// "Failing" or "Rejected" row to "Idle" / "Passing" — silently
	// disabling the repair plugin (which only triggers on
	// FAILING/CONFLICT/REJECTED). The previous tracker entry sticks; the
	// next poll cycle retries.
	checkSet, err := vcs.ReadCheckSet(ctx, p.provider, repoPath, prNumber, prStatus.HeadSHA, vcs.CheckReadLog{
		Logger:       &p.logger,
		RateLimitLog: &p.rateLimitLog,
		Site:         "display poller",
	})
	if err != nil {
		p.logger.WithLevel(p.rateLimitLog.Level("display poller: get check results", err)).Err(err).Str("session", sessionID).Msg("display poller: get check results; preserving previous status")
		return false
	}

	reviews, err := p.provider.GetReviewComments(ctx, repoPath, prNumber)
	if err != nil {
		p.logger.WithLevel(p.rateLimitLog.Level("display poller: get review comments", err)).Err(err).Str("session", sessionID).Msg("display poller: get review comments; preserving previous status")
		return false
	}

	conflict, err := repairableConflictBlock(ctx, p.provider, repo, prStatus, p.logger, "display poller")
	if err != nil {
		p.logger.Warn().Err(err).Str("session", sessionID).Msg("display poller: classify rebase-only block; preserving previous status")
		return false
	}

	checks := checkSet.Checks
	info := vcs.ComputeDisplayStatusWith(prStatus, checks, reviews, vcs.DisplayOptions{Required: requiredChecksPolicy(ctx, p.required, repo.LocalPath)})
	info.HasBuildReceipt = checkSet.HasBuildReceipt
	info.BuildReceiptSeen = checkSet.BuildReceiptSeen
	// Carry the receipt BEFORE Set, so Ready shows on this same tick and the
	// tracker latch moves to the carried head.
	if p.maybeCarryReceipt(ctx, repo, sess, prNumber, prStatus.HeadSHA, checkSet) {
		info.HasBuildReceipt = true
	}
	if conflict && !vcs.ParkHoldsConflict(checks) {
		info.Status = vcs.DisplayStatusConflict
	}
	info.HeadSHA = prStatus.HeadSHA
	info.IsPartial = vcs.IsPartialMarked(prStatus.Title, prStatus.Body)
	// Surface mergeability so a conflict-after-green is readable from
	// get_session without a merge attempt (BOS-234). nil stays unknown.
	info.Mergeable = prStatus.Mergeable
	info.AddedLineCount = prStatus.AddedLineCount
	info.DeletedLineCount = prStatus.DeletedLineCount
	info.ChangedFileCount = prStatus.ChangedFileCount
	// Attention publication from Set hydrates checks for this head.
	p.persistSnapshot(ctx, sessionID, prStatus, checks, info)
	p.latchCheckState(ctx, sess, prStatus.HeadSHA, checks, requiredChecksPolicy(ctx, p.required, repo.LocalPath).For(prStatus.BaseBranch))
	p.tracker.Set(sessionID, info)
	p.observeEvidence(ctx, sessionID, repoPath, prNumber, prStatus, checks, info)

	// A session Blocked by a stale fix-loop exhaustion is never re-examined by
	// the state-machine poller (pollableState excludes Blocked), so once the PR
	// is genuinely clean+green+mergeable nothing clears the block and
	// merge_session stays wedged. The display poller already has live PR state
	// here, so downgrade it (BOS-235 Bug 1, direction 2).
	p.maybeClearStaleFixLoopBlock(ctx, sessionID, prStatus, checks, info)
	return true
}

// carriedReceiptDescriptionPrefix marks a boss/build receipt bossd carried
// forward rather than one a skill posted. Documented in
// docs/skills/commit-status-receipts.md.
const carriedReceiptDescriptionPrefix = "carried by bossd from "

// maybeCarryReceipt posts a carried boss/build receipt on head when the
// session's own worktree pushed it on top of the last receipted head
// (BOS-1452) and head carries the same content as that receipted head, and
// reports whether a receipt is now on head. The receipt is carried only
// across content-identical commits (same tree, e.g. an empty commit): a head
// whose content changed after review is unreviewed, so bossd never receipts it
// and verify parks it as no-receipt; whether anything else may receipt it is
// the ready gate's call (skills-toolbox/build/ready-gate.mjs), not this poller's.
// Conditions are checked cheapest first; the git probes run only for a
// session whose head moved off a latched receipt with no boss/build status of
// its own. A failed probe or post is never fatal: it claims no receipt and the
// next poll retries.
func (p *DisplayPoller) maybeCarryReceipt(ctx context.Context, repo *models.Repo, sess *models.Session, prNumber int, head string, checkSet vcs.CheckSet) bool {
	if p.receiptPoster == nil || p.receiptProbe == nil {
		return false
	}
	prev := p.tracker.Get(sess.ID)
	if prev == nil || prev.ReceiptHeadSHA == "" {
		return false
	}
	from := prev.ReceiptHeadSHA
	if head == "" || head == from {
		return false
	}
	if checkSet.BuildReceiptSeen {
		return false
	}
	if sess.WorktreePath == "" || sess.BranchName == "" {
		return false
	}
	pushed, err := p.receiptProbe.SessionPushedHead(ctx, sess.WorktreePath, sess.BranchName, from, head)
	if err != nil || !pushed {
		// Evaluated every tick for a session in this state: Debug only.
		p.logger.Debug().Err(err).
			Str("session_id", sess.ID).
			Int("pr_number", prNumber).
			Str("from", from).
			Str("to", head).
			Msg("display poller: head not carried; not this session's own push on the receipted head")
		return false
	}
	// SessionPushedHead already proved strict descent, so "same patch" reduces
	// to tree equality: any commit that changed content is unreviewed.
	same, err := p.receiptProbe.SameTree(ctx, sess.WorktreePath, from, head)
	if err != nil || !same {
		p.logger.Debug().Err(err).
			Str("session_id", sess.ID).
			Int("pr_number", prNumber).
			Str("from", from).
			Str("to", head).
			Msg("display poller: head not carried; content differs from the receipted head or the tree probe failed")
		return false
	}
	err = p.receiptPoster.PostCommitStatus(ctx, repo.OriginURL, head, vcs.CommitStatus{
		Context:     vcs.BuildReceiptContext,
		State:       "success",
		Description: carriedReceiptDescriptionPrefix + shortSHA(from),
	})
	if err != nil {
		p.logger.Warn().Err(err).
			Str("session_id", sess.ID).
			Int("pr_number", prNumber).
			Str("from", from).
			Str("to", head).
			Msg("display poller: post carried boss/build receipt failed; will retry next poll")
		return false
	}
	if inv, ok := p.provider.(vcs.ReadInvalidator); ok {
		inv.InvalidatePR(repo.OriginURL, prNumber)
	}
	p.logger.Info().
		Str("session_id", sess.ID).
		Int("pr_number", prNumber).
		Str("from", from).
		Str("to", head).
		Msg("carried boss/build receipt")
	return true
}

// shortSHA is the first 12 characters of sha (all of it when shorter).
func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// maybeClearStaleFixLoopBlock auto-unblocks a session sitting in Blocked with
// the FixLoopExhausted reason when the live PR is observed clean + green +
// mergeable. It is deliberately narrow: it only ever touches the
// FixLoopExhausted reason (genuine human-required blocks are left alone), and
// only when the PR is Open, mergeable is a concrete true, no checks are still
// running, and the computed status is a green terminal-ready state
// (Passing or Approved).
func (p *DisplayPoller) maybeClearStaleFixLoopBlock(ctx context.Context, sessionID string, prStatus *vcs.PRStatus, checks []vcs.CheckResult, info vcs.DisplayInfo) {
	if info.Status != vcs.DisplayStatusPassing && info.Status != vcs.DisplayStatusApproved {
		return
	}
	if prStatus.State != vcs.PRStateOpen {
		return
	}
	if prStatus.Mergeable == nil || !*prStatus.Mergeable {
		return
	}
	if anyCheckRunning(checks) {
		return
	}

	sess, err := p.sessions.Get(ctx, sessionID)
	if err != nil {
		p.logger.Warn().Err(err).Str("session", sessionID).Msg("display poller: get session for stale-block check")
		return
	}
	staleFixLoopBlock := func(s *models.Session) bool {
		return s.State == machine.Blocked && s.BlockedReason != nil && *s.BlockedReason == sessionreason.FixLoopExhausted()
	}
	if !staleFixLoopBlock(sess) {
		return
	}
	// Blocked released the PR and branch, so another session may have taken
	// them over since; unblocking now would put two live sessions on one PR.
	sess, release, ok := lockRevival(ctx, p.sessions, sess, p.logger, "display poller: stale fix_loop_exhausted unblock", staleFixLoopBlock)
	if !ok {
		return
	}
	defer release()

	// Fire Unblock on a machine restored to Blocked; actionClearBlocked resets
	// BlockedReason + AttemptCount in the machine, and we persist the same.
	sm := machine.NewWithContext(machine.Blocked, &machine.SessionContext{
		AttemptCount:  sess.AttemptCount,
		MaxAttempts:   machine.MaxAttempts,
		BlockedReason: *sess.BlockedReason,
	})
	if err := sm.FireCtx(ctx, machine.Unblock); err != nil {
		p.logger.Warn().Err(err).Str("session", sessionID).Msg("display poller: fire unblock for stale fix_loop_exhausted block")
		return
	}

	newState := int(sm.State())
	zeroAttempts := 0
	var clearReason *string  // *nil → set blocked_reason NULL
	var clearHeadSHA *string // *nil → set last_attempt_head_sha NULL
	if _, err := p.sessions.Update(ctx, sessionID, db.UpdateSessionParams{
		State:              &newState,
		AttemptCount:       &zeroAttempts,
		BlockedReason:      &clearReason,
		LastAttemptHeadSHA: &clearHeadSHA,
	}); err != nil {
		p.logger.Warn().Err(err).Str("session", sessionID).Msg("display poller: persist stale fix_loop_exhausted unblock")
		return
	}

	p.logger.Info().
		Str("session", sessionID).
		Str("new_state", sm.State().String()).
		Msg("display poller: fix_loop_exhausted cleared, unblock fired on clean green PR")
}

// reconcileTerminalPRForSession reconciles persisted state for a session whose
// PR the provider now reports resolved (merged or closed). It returns an error
// only when a reconcile it attempted could not be persisted, so the caller can
// decline to record a terminal tracker entry and retry on the next poll (a nil
// return means the row is already clean or was reconciled here):
//
//   - Active non-terminal rows: fire the terminal transition and persist it.
//     This is the fallback for missed realtime webhooks.
//   - Wedged in Blocked: same terminal transition, plus the machine's
//     OnExit(actionClearBlocked) resets the block reason + attempt count.
//   - Already terminal (Merged/Closed) but still carrying a stale block reason —
//     e.g. a pre-fix PRClosed webhook advanced a Blocked session to Closed while
//     the old handler wrote only State. Nothing else revisits such a row (poll /
//     RefreshPR skip terminal tracker entries and pollableState excludes terminal
//     states) and web sessionWarningHints surfaces a bare blockedReason, so the
//     stale hint would linger forever. Clear the residual metadata in place, with
//     no transition (the state is already correct).
//
// The in-place metadata clear emits no completion notification, but the
// non-terminal transition branch does: reconcileNonTerminalToResolved calls
// notifyCompletion, which is what lets MergeSession's synchronous post-merge
// refresh settle the task mapping before its RPC returns.
//
// It archives too, on the merged branch only: reconcileNonTerminalToResolved
// calls the shared archiveSessionAfterMergeIfEnabled, the same hook the
// dispatcher's PRMerged handler runs. A daemon that never receives the
// PR-merged webhook therefore still auto-archives, instead of depending on the
// state poller reaching the row first (once this reconcile lands Merged,
// pollableState excludes it). A closed PR never archives, matching the
// dispatcher's deliberate merge-only rule.
func (p *DisplayPoller) reconcileTerminalPRForSession(ctx context.Context, sessionID string, prStatus *vcs.PRStatus) error {
	if prStatus.State != vcs.PRStateMerged && prStatus.State != vcs.PRStateClosed {
		return nil
	}

	sess, err := p.sessions.Get(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("get session for terminal-PR reconcile: %w", err)
	}

	switch {
	case !isResolvedTerminalState(sess.State):
		return p.reconcileNonTerminalToResolved(ctx, sessionID, sess, prStatus)
	case isResolvedTerminalState(sess.State) && sess.BlockedReason != nil:
		// Terminal row with residual metadata: clear in place, no transition.
		params := db.UpdateSessionParams{}
		clearBlockMetadata(&params)
		if _, err := p.sessions.Update(ctx, sessionID, params); err != nil {
			return fmt.Errorf("clear residual block metadata on terminal session: %w", err)
		}
		p.logger.Info().
			Str("session", sessionID).
			Str("state", sess.State.String()).
			Msg("display poller: cleared stale block reason on already-terminal session")
		return nil
	default:
		return nil
	}
}

// reconcileNonTerminalToResolved fires the terminal transition on a session whose
// PR has resolved, persisting the state plus any block metadata that
// OnExit(actionClearBlocked) reset in the machine.
func (p *DisplayPoller) reconcileNonTerminalToResolved(ctx context.Context, sessionID string, sess *models.Session, prStatus *vcs.PRStatus) error {
	reason := ""
	if sess.BlockedReason != nil {
		reason = *sess.BlockedReason
	}
	sm := machine.NewWithContext(sess.State, &machine.SessionContext{
		AttemptCount:  sess.AttemptCount,
		MaxAttempts:   machine.MaxAttempts,
		BlockedReason: reason,
	})

	event := machine.PRMerged
	if prStatus.State == vcs.PRStateClosed {
		event = machine.PRClosed
	}
	if !sm.CanFire(event) {
		if sess.State == 0 {
			return nil
		}
		return fmt.Errorf("terminal PR event %s cannot fire from state %s", event.String(), sess.State.String())
	}
	if err := sm.FireCtx(ctx, event); err != nil {
		return fmt.Errorf("fire terminal transition for resolved PR: %w", err)
	}

	newState := int(sm.State())
	params := db.UpdateSessionParams{State: &newState}
	if sess.State == machine.Blocked || sess.BlockedReason != nil {
		clearBlockMetadata(&params)
	}
	if _, err := p.sessions.Update(ctx, sessionID, params); err != nil {
		return fmt.Errorf("persist terminal-PR reconcile: %w", err)
	}

	outcome := domain.TaskMappingStatusCompleted
	if prStatus.State == vcs.PRStateClosed {
		outcome = domain.TaskMappingStatusFailed
	}
	p.notifyCompletion(ctx, sessionID, outcome)
	// Merge-only, mirroring the dispatcher: a PR *close* must never archive.
	// Tested positively (== merged) rather than as "not closed": the caller has
	// already filtered to merged-or-closed, but a future second caller must not
	// silently turn an open PR into an archive.
	if prStatus.State == vcs.PRStateMerged {
		archiveSessionAfterMergeIfEnabled(ctx, p.repos, p.archiver, p.archiveTracker, p.logger, sess)
	}

	p.logger.Info().
		Str("session", sessionID).
		Str("new_state", sm.State().String()).
		Msg("display poller: session reconciled to terminal state on resolved PR")
	return nil
}

// isResolvedTerminalState reports whether a machine state is one of the two
// PR-resolved terminals (Merged or Closed) — the states an already-resolved row
// can sit in while still carrying stale block metadata.
func isResolvedTerminalState(s machine.State) bool {
	return s == machine.Merged || s == machine.Closed
}

// anyCheckRunning reports whether any check has not yet completed. Used to hold
// off the stale-block downgrade while CI is still settling.
func anyCheckRunning(checks []vcs.CheckResult) bool {
	for _, c := range checks {
		if c.Status != vcs.CheckStatusCompleted {
			return true
		}
	}
	return false
}

func prStateString(state vcs.PRState) string {
	switch state {
	case vcs.PRStateOpen:
		return "open"
	case vcs.PRStateClosed:
		return "closed"
	case vcs.PRStateMerged:
		return "merged"
	default:
		return "unknown"
	}
}

func isTerminalDisplayStatus(status vcs.DisplayStatus) bool {
	return status == vcs.DisplayStatusMerged || status == vcs.DisplayStatusClosed
}

// isSettledEnd reports whether a display entry is a merged or closed PR's end
// carrying the head it ended on, so poll() and RefreshPR need not read the
// provider for it. The PR-merged/closed webhook's entry carries no head and is
// not settled: the next read records the end on the head the provider reports,
// or finds the PR reopened.
func isSettledEnd(entry *status.DisplayEntry) bool {
	return entry != nil && isTerminalDisplayStatus(entry.Status) && entry.HeadSHA != ""
}

func (p *DisplayPoller) persistSnapshot(ctx context.Context, sessionID string, prStatus *vcs.PRStatus, checks []vcs.CheckResult, info vcs.DisplayInfo) {
	p.insertSnapshot(ctx, sessionID, prStatus.HeadSHA, checks, info.Status, time.Time{})
}

// insertSnapshot persists one check snapshot; a zero polledAt is stamped by
// the store. nil-safe on the store.
func (p *DisplayPoller) insertSnapshot(ctx context.Context, sessionID, headSHA string, checks []vcs.CheckResult, st vcs.DisplayStatus, polledAt time.Time) {
	if p.snapshots == nil {
		return
	}
	raw, err := json.Marshal(checks)
	if err != nil {
		p.logger.Warn().Err(err).Str("session", sessionID).Msg("display poller: marshal checks for snapshot")
		return
	}
	if err := p.snapshots.Create(ctx, db.CheckSnapshot{
		SessionID:      sessionID,
		PolledAt:       polledAt,
		HeadSHA:        headSHA,
		RawJSON:        string(raw),
		ComputedStatus: int(st),
	}); err != nil {
		p.logger.Warn().Err(err).Str("session", sessionID).Msg("display poller: persist check snapshot")
	}
}

// settleEndedPR carries a merged or closed PR's end into the persisted
// snapshot history and the evidence reader. pollSession records an end it
// reads through it, and poll() settles through it every cycle a terminal entry
// carrying its head (RefreshSessionPR's) is skipped, since RefreshSessionPR
// sets the entry without recording a snapshot or telling the reader; without
// this the timeline — which reads the PR's status from the newest snapshot —
// would keep the open PR's last wait current, and the head the PR ended on
// would never get its ended evidence read.
//
// The end is recorded on one head, which the snapshot history and the reader
// then share (the timeline matches evidence against the newest snapshot's
// head): see endedHead. A reopened PR needs nothing here: its entry turns
// non-terminal, poll() resumes, and newer open snapshots supersede the
// terminal one. The ended observation is reported every cycle; the reader
// reads an ended head once, and again only after a failed read once its
// refresh interval has passed.
func (p *DisplayPoller) settleEndedPR(ctx context.Context, repoPath, sessionID string, prNumber int, entry *status.DisplayEntry) {
	// An end with no head has nothing to record: the entry stays head-less, so
	// the next poll reads the PR again.
	if entry.HeadSHA == "" {
		return
	}
	head, ok := p.endedHead(ctx, sessionID, entry)
	if !ok || head == "" || p.evidence == nil {
		return
	}
	p.evidence.Observe(ctx, evidence.Observation{
		SessionID: sessionID,
		RepoPath:  repoPath,
		PRNumber:  prNumber,
		HeadSHA:   head,
	})
}

// endedHead returns the head a merged or closed PR ended on, recording the end
// as a snapshot when the newest snapshot does not already say so. The head is
// the newest snapshot's when that snapshot is terminal; otherwise it is the
// entry's, and one terminal snapshot is inserted on it, dated by the entry but
// never before the snapshot it supersedes (a poll in flight when the PR ended
// can persist an open snapshot after the end), so later cycles find it newest
// and write nothing. ok is false when the snapshot history could not be read;
// the next cycle retries.
func (p *DisplayPoller) endedHead(ctx context.Context, sessionID string, entry *status.DisplayEntry) (head string, ok bool) {
	if p.snapshots == nil {
		return entry.HeadSHA, true
	}
	newest, err := p.snapshots.ListBySession(ctx, sessionID, 1)
	if err != nil {
		p.logger.Warn().Err(err).Str("session", sessionID).Msg("display poller: read newest check snapshot of an ended PR")
		return "", false
	}
	at := entry.UpdatedAt
	if len(newest) > 0 {
		latest := newest[0]
		if isTerminalDisplayStatus(vcs.DisplayStatus(latest.ComputedStatus)) {
			return latest.HeadSHA, true
		}
		if at.Before(latest.PolledAt) {
			at = latest.PolledAt
		}
	}
	p.insertSnapshot(ctx, sessionID, entry.HeadSHA, nil, entry.Status, at)
	return entry.HeadSHA, true
}
