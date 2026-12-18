package callback

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/ghusage"
	"github.com/recurser/bossd/internal/prstate"
	"github.com/rs/zerolog"
)

// evaluatorStore is the subset of db.GitHubCallbackStore the evaluator uses.
// db.GitHubCallbackStore satisfies it.
type evaluatorStore interface {
	List(ctx context.Context, filter db.ListGitHubCallbacksFilter) ([]*domain.GitHubCallback, error)
	MarkBaselineObserved(ctx context.Context, id string, now time.Time) error
	MarkGroupTriggered(ctx context.Context, id, event string, now time.Time) (*domain.GitHubCallback, error)
	MarkUnreachable(ctx context.Context, id, event string, now time.Time) error
	RecordBlockedNotice(ctx context.Context, params db.RecordGitHubCallbackBlockedNoticeParams) (*domain.GitHubCallback, error)
}

// prStatusProvider is the subset of vcs.Provider the evaluator queries for
// authoritative PR/check state, plus the head SHA's workflow runs (which only
// the github provider offers; it is deliberately not on vcs.Provider).
type prStatusProvider interface {
	GetPRStatus(ctx context.Context, repoPath string, prID int) (*vcs.PRStatus, error)
	GetCheckResults(ctx context.Context, repoPath string, prID int) ([]vcs.CheckResult, error)
	ListWorkflowRuns(ctx context.Context, repoPath, headSHA string) ([]vcs.WorkflowRun, error)
}

// Evaluator verifies authoritative GitHub state for a PR and fires (triggers)
// every active callback whose requested event is currently satisfied. It never
// trusts the webhook payload alone: a signal only prompts a re-check, and only
// the store's atomic MarkGroupTriggered advances a callback.
type Evaluator struct {
	store    evaluatorStore
	provider prStatusProvider
	now      func() time.Time
	logger   zerolog.Logger
	retirer  *Retirer
	health   webhookHealth        // optional; nil reconciles every PR every pass
	required requiredChecksSource // optional; nil requires no named checks
	wake     *domain.Waker        // optional; nudges the delivery worker after a trigger
	// rateLimitLog logs each read site's quota refusal once per window.
	rateLimitLog vcs.RateLimitLog

	evalMu    sync.Mutex
	lastEvals map[prKey]time.Time
}

// webhookHealth reports whether GitHub webhooks currently reach the daemon for
// a repo. upstream.WebhookHealth implements it.
type webhookHealth interface {
	WebhookDeliveryHealthy(repo string) bool
}

// requiredChecksSource resolves a repo reference to the repo's configured
// required-check policy. checkpolicy.Resolver implements it.
type requiredChecksSource interface {
	RequiredChecks(ctx context.Context, repoRef string) vcs.RequiredChecks
}

// SetRequiredChecks wires the repo required-check policy, so checks_passed and
// checks_passed_ready stay unsatisfied on a head whose required checks have not
// run. Must be called before the evaluator is shared. nil-safe.
func (e *Evaluator) SetRequiredChecks(src requiredChecksSource) { e.required = src }

// SetWake wires the delivery worker's waker, signalled after each successful
// trigger so delivery does not wait for the next poll. Must be called before
// the evaluator is shared. nil-safe.
func (e *Evaluator) SetWake(w *domain.Waker) { e.wake = w }

// requiredFor returns the check names rp requires on a PR into status's base.
func (e *Evaluator) requiredFor(ctx context.Context, rp string, status *vcs.PRStatus) []string {
	if e.required == nil {
		return nil
	}
	base := ""
	if status != nil {
		base = status.BaseBranch
	}
	return e.required.RequiredChecks(ctx, rp).For(base)
}

// reconcileSafetyNetInterval is how often ReconcileAll still re-reads a PR in a
// repo whose webhooks reach the daemon. Every change on such a PR already runs
// EvaluatePR from the webhook dispatcher; the periodic pass only has to catch a
// delivery bosso dropped.
const reconcileSafetyNetInterval = 10 * time.Minute

type prKey struct {
	owner string
	name  string
	pr    int
}

// SetWebhookHealth wires the webhook-delivery tracker ReconcileAll consults.
// Must be called before the evaluator is shared. nil-safe.
func (e *Evaluator) SetWebhookHealth(h webhookHealth) {
	e.health = h
}

// SetRetirer wires terminal-session reconciliation. Call before sharing the evaluator.
// A nil retirer preserves the existing PR-only evaluation behavior.
func (e *Evaluator) SetRetirer(r *Retirer) { e.retirer = r }

func (e *Evaluator) markEvaluated(k prKey, at time.Time) {
	e.evalMu.Lock()
	defer e.evalMu.Unlock()
	if e.lastEvals == nil {
		e.lastEvals = make(map[prKey]time.Time)
	}
	e.lastEvals[k] = at
}

// forgetEvaluatedExcept drops last-evaluation times for PRs that no longer have
// an active callback, so the map is bounded by the live callback set.
func (e *Evaluator) forgetEvaluatedExcept(live map[prKey]struct{}) {
	e.evalMu.Lock()
	defer e.evalMu.Unlock()
	for k := range e.lastEvals {
		if _, ok := live[k]; !ok {
			delete(e.lastEvals, k)
		}
	}
}

// reconcileDue reports whether ReconcileAll should re-read k now.
func (e *Evaluator) reconcileDue(k prKey, now time.Time) bool {
	if e.health == nil || !e.health.WebhookDeliveryHealthy(repoPath(k.owner, k.name)) {
		return true
	}
	e.evalMu.Lock()
	defer e.evalMu.Unlock()
	last, ok := e.lastEvals[k]
	return !ok || now.Sub(last) >= reconcileSafetyNetInterval
}

// NewEvaluator constructs an Evaluator. now may be nil (defaults to time.Now).
func NewEvaluator(store evaluatorStore, provider prStatusProvider, now func() time.Time, logger zerolog.Logger) *Evaluator {
	if now == nil {
		now = time.Now
	}
	return &Evaluator{store: store, provider: provider, now: now, logger: logger, rateLimitLog: vcs.RateLimitLog{Now: now}}
}

// repoPath is the identifier the github provider expects (name-with-owner,
// "owner/name"). github.Provider.repoFlag runs vcs.GitHubNWO over it and falls
// back to the raw value when it carries no github.com host, so a bare
// "owner/name" is passed through to `gh --repo` unchanged.
func repoPath(owner, name string) string {
	return fmt.Sprintf("%s/%s", owner, name)
}

type prStateReading struct {
	status        *vcs.PRStatus
	checks        []vcs.CheckResult
	runsSettled   bool
	dispatchedErr error
}

// ChecksPassedReady reports the same authoritative green-and-ready predicate
// used by callback evaluation. Reads share the webhook dispatcher's VCS cache.
func (e *Evaluator) ChecksPassedReady(ctx context.Context, owner, name string, pr int) (headSHA string, ready bool, err error) {
	if pr <= 0 || owner == "" || name == "" {
		return "", false, nil
	}
	reading, err := e.readPRState(vcs.WithCachedReads(ctx), repoPath(owner, name), pr)
	if err != nil {
		return "", false, err
	}
	if reading.status != nil {
		headSHA = reading.status.HeadSHA
	}
	return headSHA, satisfiedTriggers(reading.status, reading.checks, e.requiredFor(ctx, repoPath(owner, name), reading.status), reading.runsSettled)[models.GitHubCallbackTriggerChecksPassedReady], nil
}

// readPRState reads the PR status, its checks and, when green or cancelled, its
// workflow runs. These reads feed merge decisions, so they are marked
// reserve-tier: below the standard background quota floor they keep reading
// down to the reserve floor (see vcs.WithReserveQuotaReads).
func (e *Evaluator) readPRState(ctx context.Context, rp string, prNumber int) (prStateReading, error) {
	ctx = vcs.WithReserveQuotaReads(ctx)
	status, err := e.provider.GetPRStatus(ctx, rp, prNumber)
	if err != nil {
		e.logger.WithLevel(e.rateLimitLog.Level("get PR status", err)).Err(err).Str("repo", rp).Int("pr", prNumber).
			Msg("callback evaluator: get PR status failed")
		return prStateReading{}, fmt.Errorf("get PR status %s#%d: %w", rp, prNumber, err)
	}
	headSHA := ""
	if status != nil {
		headSHA = status.HeadSHA
	}
	required := e.requiredFor(ctx, rp, status)
	checkSet, err := vcs.ReadCheckSetRequiring(ctx, e.provider, rp, prNumber, headSHA, required, vcs.CheckReadLog{
		Logger:       &e.logger,
		RateLimitLog: &e.rateLimitLog,
		Site:         "callback evaluator",
	})
	if err != nil {
		e.logger.WithLevel(e.rateLimitLog.Level("get check results", err)).Err(err).Str("repo", rp).Int("pr", prNumber).
			Msg("callback evaluator: get check results failed")
		return prStateReading{}, fmt.Errorf("get check results %s#%d: %w", rp, prNumber, err)
	}

	checks := checkSet.Checks
	runs, read := checkSet.WorkflowRuns, checkSet.RunsRead
	attempted := checkSet.RunsRead || checkSet.RunsErr != nil
	settled := false
	if vcs.EvaluateChecksRequiring("", checks, nil, required).IsGreen() {
		if !attempted {
			runs, read = e.headRuns(ctx, rp, prNumber, status)
		}
		if read {
			settled, _ = e.runsSettled(rp, prNumber, headSHA, runs)
		}
	}
	return prStateReading{
		status:        status,
		checks:        checks,
		runsSettled:   settled,
		dispatchedErr: checkSet.DispatchedErr,
	}, nil
}

// EvaluatePR lists active callbacks for repoOwner/repoName#prNumber, queries the
// authoritative PR + check state once, and triggers every active callback whose
// requested trigger is currently satisfied. Returns quickly when no callbacks
// match. A provider error is returned to the caller (logged) and holds nothing
// open; a lost MarkGroupTriggered race (ErrGitHubCallbackTriggerConflict) or a raced
// delete (domain.ErrNotFound) is tolerated as non-error.
func (e *Evaluator) EvaluatePR(ctx context.Context, repoOwner, repoName string, prNumber int) error {
	ctx = ghusage.WithLabel(ctx, ghusage.LabelCallbacks)
	if prNumber <= 0 || repoOwner == "" || repoName == "" {
		return nil
	}
	active := models.GitHubCallbackStateActive
	cbs, err := e.store.List(ctx, db.ListGitHubCallbacksFilter{
		RepoOwner: &repoOwner,
		RepoName:  &repoName,
		PRNumber:  &prNumber,
		State:     &active,
	})
	if err != nil {
		return fmt.Errorf("list active github callbacks for %s/%s#%d: %w", repoOwner, repoName, prNumber, err)
	}
	// Terminal owners must settle even when GitHub is open or unavailable.
	if e.retirer != nil {
		if err := e.retirer.reconcilePR(ctx, cbs); err != nil {
			return err
		}
	}
	if len(cbs) == 0 {
		return nil
	}
	e.markEvaluated(prKey{cbs[0].RepoOwner, cbs[0].RepoName, prNumber}, e.now())

	rp := repoPath(cbs[0].RepoOwner, cbs[0].RepoName)
	reading, err := e.readPRState(ctx, rp, prNumber)
	if err != nil {
		return err
	}
	status, checks, runsSettled := reading.status, reading.checks, reading.runsSettled
	required := e.requiredFor(ctx, rp, status)
	satisfied := satisfiedTriggers(status, checks, required, runsSettled)
	checkState := vcs.EvaluateChecksRequiring("", checks, nil, required).State
	now := e.now()
	var fired []*domain.GitHubCallback
	for _, cb := range cbs {
		if !satisfied[cb.Trigger] {
			if err := e.evaluateUnsatisfiedCallback(ctx, cb, rp, prNumber, status, checkState, reading.dispatchedErr, now); err != nil {
				return err
			}
			continue
		}
		// A transition watch fires only on a satisfied reading that follows an
		// unsatisfied one, so a state that has held since arming never fires it.
		if cb.ShouldRequireTransition && !cb.HasObservedBaseline {
			continue
		}
		if _, err := e.store.MarkGroupTriggered(ctx, cb.ID, string(cb.Trigger), now); err != nil {
			if errors.Is(err, db.ErrGitHubCallbackTriggerConflict) || errors.Is(err, domain.ErrNotFound) {
				continue
			}
			e.logger.Warn().Err(err).Str("callback_id", cb.ID).
				Msg("callback evaluator: trigger failed")
			return fmt.Errorf("trigger callback %s: %w", cb.ID, err)
		}
		fired = append(fired, cb)
		e.wake.Wake()
		e.logger.Info().Str("callback_id", cb.ID).Str("trigger", string(cb.Trigger)).
			Str("repo", rp).Int("pr", prNumber).Msg("callback evaluator: triggered")
	}
	// After the trigger pass, so a merged wait a grouped sibling cancelled gets
	// no notice, and a chat counts as hearing the block only from a callback
	// that fired rather than one a sibling cancelled first.
	var noticeErr error
	if block, ok := readMergeBlock(status, checks, satisfied); ok {
		noticeErr = e.noticeBlockedMergeWaits(ctx, cbs, block, fired, now)
	}
	if e.retirer != nil && status != nil && (status.State == vcs.PRStateMerged || status.State == vcs.PRStateClosed) {
		return errors.Join(noticeErr, e.retirer.reconcilePR(ctx, cbs))
	}
	return noticeErr
}

func (e *Evaluator) evaluateUnsatisfiedCallback(
	ctx context.Context,
	cb *domain.GitHubCallback,
	rp string,
	prNumber int,
	status *vcs.PRStatus,
	checkState vcs.CheckVerdictState,
	dispatchedErr error,
	now time.Time,
) error {
	if triggerUnreadable(status, checkState, dispatchedErr, cb.Trigger) {
		return nil
	}
	if unreachableAfterMerge(status, checkState, cb.Trigger) {
		if err := e.store.MarkUnreachable(ctx, cb.ID, "unreachable: pr merged", now); err != nil {
			if errors.Is(err, db.ErrGitHubCallbackTriggerConflict) || errors.Is(err, domain.ErrNotFound) {
				return nil
			}
			e.logger.Warn().Err(err).Str("callback_id", cb.ID).
				Msg("callback evaluator: cancel unreachable callback failed")
			return fmt.Errorf("cancel unreachable callback %s: %w", cb.ID, err)
		}
		e.logger.Info().Str("callback_id", cb.ID).Str("trigger", string(cb.Trigger)).
			Str("repo", rp).Int("pr", prNumber).
			Msg("callback evaluator: canceled callback the merged PR can no longer satisfy")
		return nil
	}
	if cb.ShouldRequireTransition && !cb.HasObservedBaseline {
		if err := e.store.MarkBaselineObserved(ctx, cb.ID, now); err != nil {
			if errors.Is(err, db.ErrGitHubCallbackTriggerConflict) || errors.Is(err, domain.ErrNotFound) {
				return nil
			}
			e.logger.Warn().Err(err).Str("callback_id", cb.ID).
				Msg("callback evaluator: observe baseline failed")
			return fmt.Errorf("observe callback baseline %s: %w", cb.ID, err)
		}
		e.logger.Info().Str("callback_id", cb.ID).Str("trigger", string(cb.Trigger)).
			Str("repo", rp).Int("pr", prNumber).Msg("callback evaluator: baseline observed")
	}
	return nil
}

// ReconcileAll re-evaluates every distinct PR that has an active callback. Used
// at startup and after upstream (re)registration to catch enduring states
// (merged/closed/checks) that were reached while the daemon was disconnected and
// whose webhook was therefore never delivered. Errors on individual PRs are
// collected and joined; evaluation of the remaining PRs continues.
//
// It is a background pass, so its reads go through the provider's read cache.
// A PR in a repo whose webhooks reach the daemon is skipped until
// reconcileSafetyNetInterval has passed since it was last evaluated.
func (e *Evaluator) ReconcileAll(ctx context.Context) error {
	ctx = ghusage.WithLabel(vcs.WithCachedReads(ctx), ghusage.LabelCallbacks)
	active := models.GitHubCallbackStateActive
	cbs, err := e.store.List(ctx, db.ListGitHubCallbacksFilter{State: &active})
	if err != nil {
		return fmt.Errorf("list active github callbacks: %w", err)
	}
	// Terminal owners must settle even when GitHub is open or unavailable.
	if e.retirer != nil {
		if err := e.retirer.reconcilePR(ctx, cbs); err != nil {
			return err
		}
	}
	now := e.now()
	seen := make(map[prKey]struct{}, len(cbs))
	var errs []error
	for _, cb := range cbs {
		k := prKey{cb.RepoOwner, cb.RepoName, cb.PRNumber}
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		if !e.reconcileDue(k, now) {
			continue
		}
		if err := e.EvaluatePR(ctx, cb.RepoOwner, cb.RepoName, cb.PRNumber); err != nil {
			errs = append(errs, err)
		}
	}
	e.forgetEvaluatedExcept(seen)
	return errors.Join(errs...)
}

// heldWorkflowRun is the shared classification of a head run still in flight.
type heldWorkflowRun = prstate.HeldWorkflowRun

// headRuns reads workflow runs once. Missing heads and failed reads hold checks_passed.
func (e *Evaluator) headRuns(ctx context.Context, rp string, prNumber int, status *vcs.PRStatus) ([]vcs.WorkflowRun, bool) {
	if status == nil || status.HeadSHA == "" {
		e.logger.Warn().Str("repo", rp).Int("pr", prNumber).
			Msg("callback evaluator: no head SHA; checks_passed held until workflow runs are readable")
		return nil, false
	}
	runs, err := e.provider.ListWorkflowRuns(ctx, rp, status.HeadSHA)
	if err != nil {
		e.logger.WithLevel(e.rateLimitLog.Level("list workflow runs", err)).Err(err).Str("repo", rp).Int("pr", prNumber).
			Str("head_sha", status.HeadSHA).Msg("callback evaluator: list workflow runs failed; checks_passed held")
		return nil, false
	}
	return runs, true
}

// runsSettled classifies and logs runs already read for this head.
func (e *Evaluator) runsSettled(rp string, prNumber int, headSHA string, runs []vcs.WorkflowRun) (bool, []heldWorkflowRun) {
	held := prstate.HeldHeadRuns(headSHA, runs)
	if len(held) == 0 {
		return true, nil
	}
	level := zerolog.DebugLevel
	message := "callback evaluator: checks_passed held; head workflow runs in flight"
	if prstate.AwaitsApproval(held) {
		level = zerolog.WarnLevel
		message = "callback evaluator: checks_passed held; head workflow run awaits approval"
	}
	e.logger.WithLevel(level).Str("repo", rp).Int("pr", prNumber).Str("head_sha", headSHA).
		Interface("held_runs", held).Msg(message)
	return false, held
}

// triggerUnreadable reports whether an unreadable dispatched-check read leaves
// trigger's current satisfaction unknown, so EvaluatePR must not record a
// transition baseline from the incomplete rollup.
func triggerUnreadable(status *vcs.PRStatus, checkState vcs.CheckVerdictState, dispatchedErr error, trigger models.GitHubCallbackTrigger) bool {
	if dispatchedErr == nil {
		return false
	}
	switch trigger {
	case models.GitHubCallbackTriggerChecksFailed:
		return checkState != vcs.CheckVerdictFailing
	case models.GitHubCallbackTriggerChecksPassed:
		return checkState != vcs.CheckVerdictFailing && checkState != vcs.CheckVerdictPending
	case models.GitHubCallbackTriggerChecksPassedReady:
		if status != nil && (status.State != vcs.PRStateOpen || status.Draft) {
			return false
		}
		return checkState != vcs.CheckVerdictFailing && checkState != vcs.CheckVerdictPending
	default:
		return false
	}
}

// unreachableAfterMerge reports whether an unsatisfied trigger can never fire
// because the PR has merged. Left active, such a callback is re-read from
// GitHub on every reconcile until its 24h expiry — a boss-build wait arms both
// checks_passed and checks_failed, and the loser of a green merge otherwise
// sits there for a day.
//
//   - closed, ready_for_review, checks_passed_ready need a PR that is not
//     merged (closed means closed-unmerged; the other two need an open PR).
//   - checks_failed is dead once the head's checks finished green.
//   - checks_passed is dead once a head check failed.
//
// Checks still pending (or unreadable) keep both checks triggers alive: the
// head's checks can still complete after a merge. A closed-unmerged PR is not
// final — it can be reopened — so nothing is retired for it.
func unreachableAfterMerge(status *vcs.PRStatus, checkState vcs.CheckVerdictState, trigger models.GitHubCallbackTrigger) bool {
	if status == nil || status.State != vcs.PRStateMerged {
		return false
	}
	switch trigger {
	case models.GitHubCallbackTriggerClosed,
		models.GitHubCallbackTriggerReadyForReview,
		models.GitHubCallbackTriggerChecksPassedReady:
		return true
	case models.GitHubCallbackTriggerChecksFailed:
		return checkState == vcs.CheckVerdictGreen
	case models.GitHubCallbackTriggerChecksPassed:
		return checkState == vcs.CheckVerdictFailing
	default:
		return false
	}
}

// satisfiedTriggers derives which triggers the authoritative state currently
// satisfies. A trigger absent from the map is not satisfied.
//
//   - merged:               PR is merged.
//   - closed:               PR is closed and NOT merged (PRStateMerged is distinct).
//   - checks_passed:        check verdict is green (every required check ran)
//     AND every head workflow run has completed (runsSettled).
//   - checks_failed:        at least one completed check failed/timed_out/cancelled.
//   - ready_for_review:     PR is open and not a draft (the draft-to-ready flip).
//   - checks_passed_ready:  checks_passed AND the PR is open and not a draft.
//
// Pending checks satisfy neither passed nor failed; a completed failure still
// satisfies checks_failed even if other checks are still pending.
func satisfiedTriggers(status *vcs.PRStatus, checks []vcs.CheckResult, required []string, runsSettled bool) map[models.GitHubCallbackTrigger]bool {
	out := make(map[models.GitHubCallbackTrigger]bool, 6)
	openAndReady := false
	if status != nil {
		switch status.State {
		case vcs.PRStateMerged:
			out[models.GitHubCallbackTriggerMerged] = true
		case vcs.PRStateClosed:
			out[models.GitHubCallbackTriggerClosed] = true
		case vcs.PRStateOpen:
			if !status.Draft {
				out[models.GitHubCallbackTriggerReadyForReview] = true
				openAndReady = true
			}
		}
	}

	checkVerdict := vcs.EvaluateChecksRequiring("", checks, nil, required)
	if checkVerdict.State == vcs.CheckVerdictFailing {
		out[models.GitHubCallbackTriggerChecksFailed] = true
	}
	checksPassed := checkVerdict.IsGreen() && runsSettled
	if checksPassed {
		out[models.GitHubCallbackTriggerChecksPassed] = true
	}
	// checks_passed_ready additionally requires state == open (not just
	// !Draft): a merged or closed PR reports Draft == false too, so
	// draft-negation alone would let a closed/merged PR falsely satisfy this
	// trigger. Gating on openAndReady (which already implies State == Open)
	// keeps closed/merged PRs excluded.
	if checksPassed && openAndReady {
		out[models.GitHubCallbackTriggerChecksPassedReady] = true
	}
	return out
}
