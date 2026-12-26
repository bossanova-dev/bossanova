package upstream

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/rs/zerolog"
)

// callbackEvalTimeout bounds a detached callback-evaluation goroutine so a hung
// GitHub round-trip cannot leak indefinitely. Generous relative to normal API
// latency; the acknowledgement path never waits on it regardless.
const callbackEvalTimeout = 30 * time.Second

// PRRefresher refreshes display state for sessions associated with one PR.
type PRRefresher interface {
	RefreshPR(ctx context.Context, repoOriginURL string, prNumber int) error
}

// CommentRefresher is a PRRefresher with a refresh for a PR conversation
// comment, whose evidence it reads at once rather than when its read throttle
// allows (session.DisplayPoller).
type CommentRefresher interface {
	RefreshPRComments(ctx context.Context, repoOriginURL string, prNumber int) error
}

// refreshPR refreshes the PR a webhook named, as a comment refresh for an
// issue_comment delivery when the refresher has one.
func (d *WebhookDispatcher) refreshPR(ctx context.Context, ev *pb.WebhookEvent, prNumber int) error {
	if comments, ok := d.refresher.(CommentRefresher); ok && ev.GetEventType() == "issue_comment" {
		return comments.RefreshPRComments(ctx, ev.GetRepoOriginUrl(), prNumber)
	}
	return d.refresher.RefreshPR(ctx, ev.GetRepoOriginUrl(), prNumber)
}

// CallbackEvaluator verifies authoritative GitHub state for a PR and fires any
// matching durable callbacks. The dispatcher invokes it after resolving the
// affected PR from a webhook. Implemented by callback.Evaluator; optional.
type CallbackEvaluator interface {
	EvaluatePR(ctx context.Context, repoOwner, repoName string, prNumber int) error
}

// VerifyEventNotifier queues PR-scoped verify work without blocking webhook acknowledgement.
type VerifyEventNotifier interface {
	Notify(context.Context, *pb.WebhookEvent, int)
}

// PRPoller runs the state-machine poller's checks for one PR on demand. It is
// the only way a delivery moves a session: the poller reads GitHub and emits
// what GitHub reports, so without it a session whose repo is on the slow
// webhook safety-net poll would wait for that interval to advance.
type PRPoller interface {
	PollPR(ctx context.Context, repoOriginURL string, prNumber int)
}

// BaseMoveNotifier learns of a push to a repo branch. It marks every session
// whose PR targets that branch due for its next scheduled read (a base move
// can make a PR conflict, and no PR-scoped webhook announces it) and returns
// those PR numbers. Implemented by session.DisplayPoller; optional.
type BaseMoveNotifier interface {
	NoteBaseMoved(ctx context.Context, repoOriginURL, branch string) []int
}

// RepoReadInvalidator marks every cached read of a repo's open PRs stale. The
// dispatcher calls it for a delivery that names no PR (a push, a commit status,
// a check on a branch), since any of them may change what the repo's open-PR
// snapshot reports. Implemented by bossd's GitHub provider; optional, found by
// type assertion on the read invalidator.
type RepoReadInvalidator interface {
	InvalidateRepo(repoPath string)
}

// PRWaitNotifier wakes the PR waits blocked on a PR or a repo
// (*prstate.WaitHub). Both calls return at once and never read GitHub.
type PRWaitNotifier interface {
	NotifyPR(repo string, pr int)
	NotifyRepo(repo string)
}

// prPollTimeout bounds a detached on-demand state-machine poll.
const prPollTimeout = 2 * time.Minute

// WebhookDispatcher routes PR-scoped webhook events to the display poller.
type WebhookDispatcher struct {
	cloudControl  CloudControlPolicy
	targets       WebhookTargetObjects
	refresher     PRRefresher
	evaluator     CallbackEvaluator
	verifyEvents  VerifyEventNotifier
	invalidator   vcs.ReadInvalidator
	prPoller      PRPoller
	baseMoves     BaseMoveNotifier
	prWaits       PRWaitNotifier
	health        *WebhookHealth
	logger        zerolog.Logger
	rateLimitLog  vcs.RateLimitLog    // logs a callback evaluation's quota refusal once per window
	recheckSleep  func(time.Duration) // time.Sleep, stepped by tests
	endRecheckMu  sync.Mutex
	endRechecking map[string]bool // PRs with a re-read sequence running
	// evalDoneHook, when set (tests only), receives the done channel of each
	// detached goroutine so a test can await completion.
	// The production acknowledgement path never blocks on it.
	evalDoneHook func(done <-chan struct{})
}

func NewWebhookDispatcher(refresher PRRefresher, logger zerolog.Logger) *WebhookDispatcher {
	return &WebhookDispatcher{
		refresher:    refresher,
		recheckSleep: time.Sleep,
		logger:       logger,
	}
}

// WithCloudControl attaches the local policy. In no mode is a payload session
// input: every session change comes from a GitHub read. Under full access the
// payload may also name the PR, move base-branch re-reads (push), reach the
// verify trigger and ask for re-reads of a PR it says ended; without that
// access, or without a policy, only the envelope PR number is used.
func (d *WebhookDispatcher) WithCloudControl(policy CloudControlPolicy) *WebhookDispatcher {
	d.cloudControl = policy
	return d
}

// WebhookTargetObjects projects every local session and chat a delivery can act on.
type WebhookTargetObjects interface {
	WebhookTargets(context.Context, string, int) (string, []CommandTargetObject, error)
}

// WithWebhookTargets supplies local ownership evidence for reading a payload.
func (d *WebhookDispatcher) WithWebhookTargets(targets WebhookTargetObjects) *WebhookDispatcher {
	d.targets = targets
	return d
}

func (d *WebhookDispatcher) payloadAllowed(ctx context.Context, ev *pb.WebhookEvent) bool {
	if d.cloudControl == nil || d.targets == nil || vcs.NormalizeRepoURL(ev.GetRepoOriginUrl()) == "" {
		return false
	}
	repoID, objects, err := d.targets.WebhookTargets(ctx, ev.GetRepoOriginUrl(), int(ev.GetPullRequest()))
	if err != nil || repoID == "" {
		return false
	}
	mode, _ := d.cloudControl.RepoMode(ctx, repoID)
	if mode != config.CloudControlFull {
		return false
	}
	for _, object := range objects {
		if object.RepoID != repoID {
			return false
		}
	}
	return true
}

// WithEvaluator attaches a CallbackEvaluator invoked for the affected PR after a
// webhook resolves. Additive: existing call sites that never call this keep a
// nil evaluator (no callback evaluation). Returns d for chaining.
func (d *WebhookDispatcher) WithEvaluator(evaluator CallbackEvaluator) *WebhookDispatcher {
	d.evaluator = evaluator
	return d
}

// WithVerifyEvents attaches the optional, nonblocking verify event trigger.
func (d *WebhookDispatcher) WithVerifyEvents(v VerifyEventNotifier) *WebhookDispatcher {
	d.verifyEvents = v
	return d
}

// WithReadInvalidator attaches the VCS provider's read cache so a webhook drops
// the PR's cached state before anything re-reads it. Returns d for chaining.
func (d *WebhookDispatcher) WithReadInvalidator(invalidator vcs.ReadInvalidator) *WebhookDispatcher {
	d.invalidator = invalidator
	return d
}

// WithPRPoller attaches the state-machine poller, run detached for the PR after
// each webhook. Returns d for chaining.
func (d *WebhookDispatcher) WithPRPoller(poller PRPoller) *WebhookDispatcher {
	d.prPoller = poller
	return d
}

// WithBaseMoves attaches the notifier a branch push is reported to. Returns d
// for chaining.
func (d *WebhookDispatcher) WithBaseMoves(n BaseMoveNotifier) *WebhookDispatcher {
	d.baseMoves = n
	return d
}

// WithPRWaiters attaches the PR wait hub, woken after each invalidation so a
// woken wait's re-read misses the dropped entry. Returns d for chaining.
func (d *WebhookDispatcher) WithPRWaiters(n PRWaitNotifier) *WebhookDispatcher {
	d.prWaits = n
	return d
}

// WithWebhookHealth attaches the tracker every delivery is recorded in, which
// lets GitHub pollers slow down for repos whose webhooks arrive. Returns d for
// chaining.
func (d *WebhookDispatcher) WithWebhookHealth(health *WebhookHealth) *WebhookDispatcher {
	d.health = health
	return d
}

// eventTypeRequiresPR reports whether a GitHub webhook event type is
// intrinsically scoped to a pull request, so a missing PR number signals a
// resolution bug rather than routine non-PR traffic. The values match the
// X-GitHub-Event header strings forwarded by bosso.
func eventTypeRequiresPR(eventType string) bool {
	switch eventType {
	case "pull_request",
		"pull_request_review",
		"pull_request_review_comment",
		"pull_request_review_thread":
		return true
	default:
		return false
	}
}

func (d *WebhookDispatcher) Dispatch(ctx context.Context, ev *pb.WebhookEvent) error {
	if ev == nil {
		return fmt.Errorf("webhook event is nil")
	}
	if ev.RepoOriginUrl == "" {
		return fmt.Errorf("webhook event for PR %d missing repo origin URL", ev.PullRequest)
	}
	if d.refresher == nil {
		return fmt.Errorf("webhook dispatcher refresher not wired")
	}
	hintMode := !d.payloadAllowed(ctx, ev)
	if hintMode && ev.GetPullRequest() <= 0 {
		d.logger.Debug().Str("event_type", ev.GetEventType()).
			Str("repo_origin_url", ev.GetRepoOriginUrl()).
			Msg("webhook hint without envelope PR; skipping dispatch")
		return nil
	}
	// Ignored hints cannot keep PR state current, so they must not slow polling.
	// Full-mode deliveries still prove the pipe even without an envelope PR.
	d.health.RecordDelivery(ev.GetRepoOriginUrl())
	if !hintMode && ev.GetEventType() == "push" {
		d.dispatchPush(ctx, ev)
		return nil
	}

	prNumber := int(ev.PullRequest)
	if prNumber == 0 && !hintMode {
		prNumber = payloadPullRequest(ev.GetEventType(), ev.GetPayload())
	}
	if prNumber == 0 {
		invalidated := d.invalidateRepo(ev.GetRepoOriginUrl())
		// Only PR-scoped event types are expected to always carry a PR
		// number; for those a zero here points at a real resolution
		// bug worth a WARN. Events like ping, check_suite/check_run on
		// non-PR refs, and issue_comment on plain issues legitimately
		// resolve to zero, so they log at Debug to avoid drowning the
		// signal in routine traffic.
		level := zerolog.DebugLevel
		if eventTypeRequiresPR(ev.GetEventType()) {
			level = zerolog.WarnLevel
		}
		d.logger.WithLevel(level).
			Str("event_type", ev.GetEventType()).
			Str("repo_origin_url", ev.GetRepoOriginUrl()).
			Int("envelope_pull_request", int(ev.GetPullRequest())).
			Bool("repo_snapshot_invalidated", invalidated).
			Msg("webhook: no PR number resolved; skipping dispatch")
		return nil
	}

	// The PR just changed: drop its cached reads first, so the callback
	// evaluation, the state-machine poll and the display refresh below all read
	// GitHub rather than a pre-webhook answer.
	if d.invalidator != nil {
		d.invalidator.InvalidatePR(ev.GetRepoOriginUrl(), prNumber)
		if d.prWaits != nil {
			d.prWaits.NotifyPR(ev.GetRepoOriginUrl(), prNumber)
		}
	}
	d.pollPR(ctx, ev.GetRepoOriginUrl(), prNumber)

	// Fire durable GitHub callbacks for the affected PR by verifying
	// authoritative state. Launched detached (see evaluateCallbacks): the
	// webhook ACK bosso returns to GitHub waits on this Dispatch completing, and
	// EvaluatePR makes GitHub round-trips, so it must never run on the
	// acknowledgement path. Returns immediately; failures are logged in the
	// background goroutine.
	d.evaluateCallbacks(ctx, ev.GetRepoOriginUrl(), prNumber)
	// Verify classifies actions and review/comment content from the payload.
	// In hint mode leave it to its authoritative cron safety net instead.
	if d.verifyEvents != nil && !hintMode {
		d.verifyEvents.Notify(ctx, ev, prNumber)
	}

	err := d.refreshPR(ctx, ev, prNumber)
	// The read above may have failed, or answered "open" moments after a merge.
	// The payload's claim that the PR ended only earns more reads.
	if !hintMode && payloadSaysPREnded(ev.GetEventType(), ev.GetPayload()) {
		d.recheckPREnd(ctx, ev.GetRepoOriginUrl(), prNumber)
	}
	if err != nil {
		return fmt.Errorf("refresh PR %s#%d from webhook: %w", ev.RepoOriginUrl, prNumber, err)
	}

	d.logger.Info().
		Str("event_type", ev.GetEventType()).
		Str("repo_origin_url", ev.GetRepoOriginUrl()).
		Int("pull_request", prNumber).
		Msg("refreshed PR from webhook")
	return nil
}

// invalidateRepo marks the repo's cached reads stale when the read
// invalidator supports it, then wakes the repo's PR waits, and reports whether
// it did. A commit status or a push names no PR, so every wait in the repo
// re-reads.
func (d *WebhookDispatcher) invalidateRepo(repoOriginURL string) bool {
	repo, ok := d.invalidator.(RepoReadInvalidator)
	if !ok {
		return false
	}
	repo.InvalidateRepo(repoOriginURL)
	if d.prWaits != nil {
		d.prWaits.NotifyRepo(repoOriginURL)
	}
	return true
}

// dispatchPush marks the repo's cached reads stale, then reports a branch push
// to the base-move notifier and drops the cached reads of every PR it marks
// due, so their next scheduled read sees the post-push mergeability. A push
// names no PR, so nothing is refreshed inline: GitHub computes mergeability
// lazily after a base push.
func (d *WebhookDispatcher) dispatchPush(ctx context.Context, ev *pb.WebhookEvent) {
	// Before the notifier marks anything due, and whatever it returns, so every
	// read it schedules misses the pre-push snapshot.
	invalidated := d.invalidateRepo(ev.GetRepoOriginUrl())
	branch, ok := pushedBranch(ev.GetPayload())
	if !ok {
		d.logger.Debug().
			Str("repo_origin_url", ev.GetRepoOriginUrl()).
			Bool("repo_snapshot_invalidated", invalidated).
			Msg("webhook: push is not a live branch; skipping")
		return
	}
	if d.baseMoves == nil {
		return
	}
	prs := d.baseMoves.NoteBaseMoved(ctx, ev.GetRepoOriginUrl(), branch)
	if d.invalidator != nil {
		for _, pr := range prs {
			d.invalidator.InvalidatePR(ev.GetRepoOriginUrl(), pr)
		}
	}
	level := zerolog.DebugLevel
	if len(prs) > 0 {
		level = zerolog.InfoLevel
	}
	d.logger.WithLevel(level).
		Str("repo_origin_url", ev.GetRepoOriginUrl()).
		Str("branch", branch).
		Ints("pull_requests", prs).
		Bool("repo_snapshot_invalidated", invalidated).
		Msg("webhook: base branch moved; PRs marked due")
}

// evaluateCallbacks verifies authoritative GitHub state and fires durable
// callbacks for repoOriginURL#prNumber. It derives owner/name from the origin
// URL (reusing vcs.GitHubNWO) and is a no-op when no evaluator is wired or the
// URL is not a parseable GitHub NWO.
//
// The evaluation is launched detached and returns immediately: EvaluatePR makes
// GitHub round-trips, and the webhook acknowledgement bosso returns to GitHub
// waits on Dispatch completing (command_dispatcher awaits Dispatch before
// WebhookAck), so running inline would put GitHub latency on the ACK path — the
// design forbids it. context.WithoutCancel keeps request-scoped values but
// survives Dispatch returning; a timeout bounds a hung call. safego.Go recovers
// panics so a callback bug can never crash the daemon.
func (d *WebhookDispatcher) evaluateCallbacks(ctx context.Context, repoOriginURL string, prNumber int) {
	if d.evaluator == nil || prNumber <= 0 {
		return
	}
	nwo := vcs.GitHubNWO(repoOriginURL)
	owner, name, ok := strings.Cut(nwo, "/")
	if !ok || owner == "" || name == "" {
		return
	}
	evalCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), callbackEvalTimeout)
	done := safego.Go(d.logger, func() {
		defer cancel()
		if err := d.evaluator.EvaluatePR(evalCtx, owner, name, prNumber); err != nil {
			d.logger.WithLevel(d.rateLimitLog.Level("callback evaluation", err)).
				Err(err).
				Str("repo_origin_url", repoOriginURL).
				Int("pull_request", prNumber).
				Msg("callback evaluation failed")
		}
	})
	if d.evalDoneHook != nil {
		d.evalDoneHook(done)
	}
}

// pollPR runs the state-machine poller for the PR, detached for the same reason
// as evaluateCallbacks: it makes GitHub round-trips and must stay off the
// webhook acknowledgement path.
func (d *WebhookDispatcher) pollPR(ctx context.Context, repoOriginURL string, prNumber int) {
	if d.prPoller == nil || prNumber <= 0 {
		return
	}
	pollCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), prPollTimeout)
	done := safego.Go(d.logger, func() {
		defer cancel()
		d.prPoller.PollPR(pollCtx, repoOriginURL, prNumber)
	})
	if d.evalDoneHook != nil {
		d.evalDoneHook(done)
	}
}
