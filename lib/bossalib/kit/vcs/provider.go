// Package vcs defines VCS-agnostic interfaces for interacting with
// version control hosting services (GitHub, GitLab, etc.).
package vcs

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rs/zerolog"
)

// Provider is the interface that VCS hosting implementations must satisfy.
// GitHub is the initial implementation; GitLab and others can be added later.
type Provider interface {
	// CreateDraftPR creates a new draft pull/merge request.
	CreateDraftPR(ctx context.Context, opts CreatePROpts) (*PRInfo, error)

	// GetPRStatus returns the current status of a pull/merge request.
	GetPRStatus(ctx context.Context, repoPath string, prID int) (*PRStatus, error)

	// GetCheckResults returns CI check results for a pull/merge request.
	GetCheckResults(ctx context.Context, repoPath string, prID int) ([]CheckResult, error)

	// GetFailedCheckLogs returns the log output for a specific failed check.
	GetFailedCheckLogs(ctx context.Context, repoPath string, checkID string) (string, error)

	// MarkReadyForReview transitions a draft PR to ready for review.
	MarkReadyForReview(ctx context.Context, repoPath string, prID int) error

	// GetReviewComments returns review comments on a pull/merge request.
	GetReviewComments(ctx context.Context, repoPath string, prID int) ([]ReviewComment, error)

	// FindPRCommentsWithMarker returns every PR conversation comment whose
	// body contains marker, most recently written first. It does not judge
	// the comments: anyone who can comment can copy a marker, so the caller
	// picks the first candidate whose author it trusts and whose body it can
	// use. An empty result means no comment carries the marker.
	FindPRCommentsWithMarker(ctx context.Context, repoPath string, prID int, marker string) ([]PRComment, error)

	// ListOpenPRs returns all open pull/merge requests for a repository.
	ListOpenPRs(ctx context.Context, repoPath string) ([]PRSummary, error)

	// ListClosedPRs returns recently-closed (not merged) pull/merge requests.
	ListClosedPRs(ctx context.Context, repoPath string) ([]PRSummary, error)

	// SearchPRsByTitleTag returns pull/merge requests across all states
	// (open, closed, and merged) whose title carries the given tracker tag
	// (e.g. "BOS-289", matched as the bracketed form "[BOS-289]"). It is used
	// to detect a ticket that has already shipped or is in flight on a sibling
	// branch that has no live session row. The caller is responsible for
	// filtering by state (e.g. treating only open/merged PRs as blocking).
	SearchPRsByTitleTag(ctx context.Context, repoPath, tag string) ([]PRSummary, error)

	// MergePR merges a pull/merge request. opts.Strategy is "merge",
	// "rebase", or "squash" (empty defaults to "merge"). When
	// opts.ExpectedHeadSHA is set the remote refuses the merge unless the PR
	// head is exactly that commit, and the refusal wraps ErrHeadMismatch. A PR
	// stacked on open ones is refused with a *StackedBelowError.
	MergePR(ctx context.Context, repoPath string, prID int, opts MergePROpts) error

	// UpdatePRTitle updates the title of an existing pull/merge request.
	UpdatePRTitle(ctx context.Context, repoPath string, prID int, title string) error

	// GetPRMergeCommit returns the merge commit SHA the remote has recorded
	// for the given PR. Returns ErrPRNotMerged if the PR is not in a merged
	// state. Used by post-merge verification to confirm the merge actually
	// landed on the base branch.
	GetPRMergeCommit(ctx context.Context, repoPath string, prID int) (string, error)

	// GetAllowedMergeStrategies returns the strategies enabled on the remote
	// repository, in the order "merge", "squash", "rebase". Used as a
	// fallback when the bossanova-configured strategy is empty or disabled
	// upstream.
	GetAllowedMergeStrategies(ctx context.Context, repoPath string) ([]string, error)
}

// CheckResultsReader is the minimal check-reading surface every Provider
// implements. ReadCheckSet prefers CheckSetReader when available.
type CheckResultsReader interface {
	GetCheckResults(ctx context.Context, repoPath string, prID int) ([]CheckResult, error)
}

// CheckSetReader is an optional capability that exposes the build receipt from
// the same read as CI checks, without widening Provider.
type CheckSetReader interface {
	GetCheckSet(ctx context.Context, repoPath string, prID int) (CheckSet, error)
}

// WorkflowRunLister is an optional capability that lists workflow runs for a
// commit SHA so ReadCheckSet can reconcile superseded cancelled checks against
// same-head replacements.
type WorkflowRunLister interface {
	ListWorkflowRuns(ctx context.Context, repoPath, headSHA string) ([]WorkflowRun, error)
}

// DispatchedCheckLister is an optional capability that lists the check runs
// of workflow_dispatch suites on exactly headSHA, which a PR's check rollup
// leaves out.
type DispatchedCheckLister interface {
	ListDispatchedChecks(ctx context.Context, repoPath, headSHA string) ([]CheckResult, error)
}

// CheckReadLog configures optional logging when ReadCheckSet or
// ReadCheckSetRequiring cannot list workflow runs or dispatched checks. A nil
// Logger disables logging; a nil RateLimitLog logs listing errors at Warn.
type CheckReadLog struct {
	Logger       *zerolog.Logger
	RateLimitLog *RateLimitLog
	Site         string
}

// ReviewedReader is an optional capability: whether somebody has reviewed a
// PR. Rewriting its commits then makes that review worthless.
type ReviewedReader interface {
	IsReviewed(ctx context.Context, repoPath string, prID int) (bool, error)
}

// CommitStatusPoster is an optional capability: post one commit status on a
// SHA. Like CheckSetReader it does not widen Provider; callers type-assert or
// receive it explicitly and skip the write when it is absent.
type CommitStatusPoster interface {
	PostCommitStatus(ctx context.Context, repoPath, sha string, s CommitStatus) error
}

// PRCommentPoster is an optional capability for posting a PR conversation comment.
type PRCommentPoster interface {
	PostPRComment(ctx context.Context, repoPath string, prID int, body string) error
}

// PRBodyUpdater is an optional Provider capability: replace a pull/merge
// request's description. Callers type-assert and skip when it is absent.
type PRBodyUpdater interface {
	UpdatePRBody(ctx context.Context, repoPath string, prID int, body string) error
}

// CommitStatus is one commit status to post. State is one of success, failure,
// pending or error; Description and TargetURL are optional.
type CommitStatus struct {
	Context     string
	State       string
	Description string
	TargetURL   string
}

// ReadCheckSet uses the receipt-aware capability when available and reconciles
// cancelled Actions workflow checks against same-head workflow runs when
// headSHA is non-empty and p implements WorkflowRunLister. When runs cannot be
// listed, the cancelled checks are retained and the failure is recorded on
// CheckSet.RunsErr (and logged via log when provided).
func ReadCheckSet(ctx context.Context, p CheckResultsReader, repoPath string, prID int, headSHA string, log ...CheckReadLog) (CheckSet, error) {
	return ReadCheckSetRequiring(ctx, p, repoPath, prID, headSHA, nil, log...)
}

// ReadCheckSetRequiring is ReadCheckSet with a list of required check names.
// It reconciles superseded cancelled checks first, then—when headSHA and
// required are non-empty, p implements DispatchedCheckLister, and at least one
// required check is missing or skipped without any non-cancelled check
// failing—reads workflow_dispatch check runs once for headSHA, merges them in,
// and reconciles any cancelled check introduced by the dispatched read.
func ReadCheckSetRequiring(ctx context.Context, p CheckResultsReader, repoPath string, prID int, headSHA string, required []string, log ...CheckReadLog) (CheckSet, error) {
	var set CheckSet
	var err error
	if reader, ok := p.(CheckSetReader); ok {
		set, err = reader.GetCheckSet(ctx, repoPath, prID)
	} else {
		var checks []CheckResult
		checks, err = p.GetCheckResults(ctx, repoPath, prID)
		set = CheckSet{Checks: checks}
	}
	if err != nil {
		return set, err
	}
	var cfg CheckReadLog
	if len(log) > 0 {
		cfg = log[0]
	}
	reconcileCancelledChecks(ctx, p, repoPath, prID, headSHA, cfg, &set)
	applyDispatchedChecks(ctx, p, repoPath, prID, headSHA, required, cfg, &set)
	if set.DispatchedRead && HasCancelledWorkflowCheck(set.Checks) {
		if set.RunsRead {
			set.Checks = ReconcileSupersededCancelled(headSHA, set.Checks, set.WorkflowRuns)
		} else if set.RunsErr == nil {
			reconcileCancelledChecks(ctx, p, repoPath, prID, headSHA, cfg, &set)
		}
	}
	return set, nil
}

func applyDispatchedChecks(ctx context.Context, p CheckResultsReader, repoPath string, prID int, headSHA string, required []string, cfg CheckReadLog, set *CheckSet) {
	if !needsDispatchedRead(headSHA, *set, required) {
		return
	}
	lister, ok := p.(DispatchedCheckLister)
	if !ok {
		return
	}
	dispatched, err := lister.ListDispatchedChecks(ctx, repoPath, headSHA)
	if err != nil {
		set.DispatchedErr = err
		logCheckReadErr(cfg, "list dispatched checks", "rollup checks retained; list dispatched checks failed", repoPath, prID, headSHA, err)
		return
	}
	set.Checks = MergeDispatchedChecks(set.Checks, dispatched)
	if set.RawChecks != nil {
		set.RawChecks = MergeDispatchedChecks(set.RawChecks, dispatched)
	}
	set.DispatchedRead = true
}

func needsDispatchedRead(headSHA string, set CheckSet, required []string) bool {
	if headSHA == "" || len(required) == 0 {
		return false
	}
	checks := set.Checks
	if !set.RunsRead {
		checks = discountCancelledWorkflowChecks(checks)
	}
	verdict := EvaluateChecksRequiring(headSHA, checks, nil, required)
	return len(verdict.NotRequested) > 0 && verdict.State != CheckVerdictFailing
}

func discountCancelledWorkflowChecks(checks []CheckResult) []CheckResult {
	if !HasCancelledWorkflowCheck(checks) {
		return checks
	}
	out := make([]CheckResult, len(checks))
	copy(out, checks)
	for i := range out {
		if cancelledWorkflowCheck(out[i]) {
			out[i].Status = CheckStatusInProgress
			out[i].Conclusion = nil
		}
	}
	return out
}

func reconcileCancelledChecks(ctx context.Context, p CheckResultsReader, repoPath string, prID int, headSHA string, cfg CheckReadLog, set *CheckSet) {
	if !HasCancelledWorkflowCheck(set.Checks) {
		return
	}
	lister, ok := p.(WorkflowRunLister)
	if !ok || headSHA == "" {
		if cfg.Logger != nil {
			cfg.Logger.Debug().Str("repo", repoPath).Int("pr", prID).
				Msg(checkReadLogPrefix(cfg.Site) + "cancelled checks retained; workflow runs unavailable")
		}
		return
	}
	runs, runsErr := lister.ListWorkflowRuns(ctx, repoPath, headSHA)
	if runsErr != nil {
		set.RunsErr = runsErr
		logCheckReadErr(cfg, "list workflow runs", "cancelled checks retained; list workflow runs failed", repoPath, prID, headSHA, runsErr)
		return
	}
	set.WorkflowRuns = runs
	set.RunsRead = true
	set.RawChecks = set.Checks
	set.Checks = ReconcileSupersededCancelled(headSHA, set.Checks, runs)
}

func logCheckReadErr(cfg CheckReadLog, op, msg, repoPath string, prID int, headSHA string, err error) {
	if cfg.Logger == nil {
		return
	}
	level := zerolog.WarnLevel
	if cfg.RateLimitLog != nil {
		level = cfg.RateLimitLog.Level(checkReadLogPrefix(cfg.Site)+op, err)
	}
	cfg.Logger.WithLevel(level).Err(err).Str("repo", repoPath).Int("pr", prID).
		Str("head_sha", headSHA).
		Msg(checkReadLogPrefix(cfg.Site) + msg)
}

func checkReadLogPrefix(site string) string {
	if site == "" {
		return ""
	}
	return site + ": "
}

// BranchHeadReader is an OPTIONAL Provider capability, type-asserted rather
// than required, that reads the commit a branch points at on the remote. A PR's
// own base SHA is not a substitute: GitHub refreshes it only when the head is
// pushed, so it stays put while the base branch advances underneath the PR.
type BranchHeadReader interface {
	GetBranchHeadSHA(ctx context.Context, repoPath, branch string) (string, error)
}

// ErrHeadMismatch is returned (wrapped) when a head-pinned merge is refused
// because the PR head is not the expected commit. The error text is the wire
// token callers match on, the same idiom as
// mergepolicy.ErrMergeStrategyIncompatible.
var ErrHeadMismatch = errors.New("HEAD_MISMATCH")

// ErrNoVerdict means the pinned head has neither a verify pass nor an approval recorded in this merge.
var ErrNoVerdict = errors.New("NO_VERDICT")

// ErrStacksUnsupported means the repository's host has no stacked pull requests.
var ErrStacksUnsupported = errors.New("stacked pull requests are not available for this repository")

// PRStacker is an optional Provider capability: arrange open pull requests
// into stacks. Callers type-assert and skip when it is absent.
type PRStacker interface {
	// SetPRBase changes the branch a pull request merges into, taking it out
	// of the stack it was in together with everything above it.
	SetPRBase(ctx context.Context, repoPath string, prID int, base string) error
	// JoinStack puts prID, with whatever is stacked on it, directly above
	// below. It does nothing when both are already in one stack or another
	// pull request already continues below, and returns ErrStacksUnsupported
	// where there are no stacks.
	JoinStack(ctx context.Context, repoPath string, below, prID int) error
}

// StackedBelowError refuses to merge a pull request that sits above open ones
// in its stack: the provider would merge those too, and nobody checked them in
// this merge.
type StackedBelowError struct {
	PR    int
	Below []int // bottom first
}

func (e *StackedBelowError) Error() string {
	names := make([]string, len(e.Below))
	for i, n := range e.Below {
		names[i] = fmt.Sprintf("#%d", n)
	}
	return fmt.Sprintf("STACKED_BELOW: PR #%d is stacked on %s; merge that first", e.PR, strings.Join(names, ", "))
}

// ErrPRNotMerged is returned by GetPRMergeCommit when the PR is not in a
// merged state (still open, closed without merge, etc.).
var ErrPRNotMerged = errors.New("PR is not merged")

// ReviewObserver is an OPTIONAL Provider capability, type-asserted rather than
// required. A provider whose GetReviewComments filters non-actionable reviews
// out of its result cannot answer "did an external reviewer run at all?" from
// that result: the GitHub provider deliberately DROPS a bot's COMMENTED review
// once that bot's threads are all resolved, so a bot that reviewed and was fully
// addressed and a bot that never ran both leave zero bot entries behind. Any
// count taken after the filter therefore reports "no reviewer" on precisely the
// healthy, fully-addressed PRs that are ready to merge.
//
// A provider implements ReviewObserver to report the raw observation its
// filtering discards. It is kept off Provider on purpose: only the merge gate's
// observability warning needs the raw tally, so a provider that filters nothing
// — and every test double — stays complete without it. Callers MUST type-assert
// and degrade gracefully when it is absent.
type ReviewObserver interface {
	// GetReviewObservation reports the reviews the provider saw on a PR BEFORE
	// any actionable-comment filtering.
	GetReviewObservation(ctx context.Context, repoPath string, prID int) (ReviewObservation, error)
}

// ReviewObservation is the raw, pre-filtering review tally for a pull/merge
// request. It answers only "what was submitted", never "what is blocking" —
// the gate decision belongs to GetReviewComments.
type ReviewObservation struct {
	// Total counts reviews in any state from any author.
	Total int

	// Bot counts reviews authored by a bot account. Zero means no external
	// review bot submitted a review at all, which is the empty-safety-net
	// condition the merge gate warns on: the gate can only block on evidence a
	// reviewer produced, so an uninstalled, rate-limited or silent bot leaves
	// it with nothing to block on.
	Bot int
}

// ErrReviewThreadsUnverified is returned by GetReviewComments when the
// provider could not determine which review threads are unresolved — the
// thread query failed, its response was unparseable, or pagination could not
// continue. Callers must treat the review state as unknown rather than as
// "nothing is blocking": the merge gate blocks on it instead of proceeding.
var ErrReviewThreadsUnverified = errors.New("review thread state could not be verified")

// ErrRateLimited is returned (wrapped) when the hosting service's API quota is
// exhausted. A provider that sees the quota run out stops calling the API until
// the quota resets and fails every call in the meantime with this error, so a
// caller should treat it as "try again after the reset", never as a fact about
// the PR.
var ErrRateLimited = errors.New("VCS API rate limit exhausted")

// Quota is one of the hosting service's API quotas as it last reported it: how
// many calls the window allows, how many are left, and when the window resets.
type Quota struct {
	Name      string
	Limit     int
	Remaining int
	ResetAt   time.Time
}

type cachedReadsKey struct{}

// WithCachedReads marks ctx as a background read that may be served from a
// provider's short-lived read cache and coalesced with an identical in-flight
// request. Pollers and other periodic loops opt in; anything that acts on the
// answer (a merge gate, a pre-merge refresh) must not, so a read without this
// mark always goes to the remote and refreshes the cache for everyone else.
func WithCachedReads(ctx context.Context) context.Context {
	return context.WithValue(ctx, cachedReadsKey{}, true)
}

// WithoutBackgroundReads makes reads that act on their answer foreground reads,
// bypassing background caches and quota floors while preserving the parent context.
func WithoutBackgroundReads(ctx context.Context) context.Context {
	return context.WithValue(context.WithValue(ctx, cachedReadsKey{}, false), reserveQuotaReadsKey{}, false)
}

// CachedReadsAllowed reports whether ctx was marked by WithCachedReads.
func CachedReadsAllowed(ctx context.Context) bool {
	allowed, _ := ctx.Value(cachedReadsKey{}).(bool)
	return allowed
}

type reserveQuotaReadsKey struct{}

// WithReserveQuotaReads marks ctx as a background read that feeds merge
// decisions (callback evaluation, verify triggers). A provider that holds
// background reads back as a quota runs low lets these spend down to the
// reserve floor rather than the standard one. The mark does not imply
// WithCachedReads.
func WithReserveQuotaReads(ctx context.Context) context.Context {
	return context.WithValue(ctx, reserveQuotaReadsKey{}, true)
}

// ReserveQuotaReads reports whether ctx was marked by WithReserveQuotaReads.
func ReserveQuotaReads(ctx context.Context) bool {
	reserve, _ := ctx.Value(reserveQuotaReadsKey{}).(bool)
	return reserve
}

// ReadInvalidator is an OPTIONAL Provider capability: a provider that caches
// reads implements it so a webhook for a PR can drop that PR's cached state
// before anything re-reads it. Callers type-assert and skip it when absent.
type ReadInvalidator interface {
	InvalidatePR(repoPath string, prID int)
}

// RateLimitResetAt returns the provider's quota reset time through wrapped errors.
func RateLimitResetAt(err error) (time.Time, bool) {
	var limited interface{ ResetAt() time.Time }
	if !errors.As(err, &limited) {
		return time.Time{}, false
	}
	reset := limited.ResetAt()
	return reset, !reset.IsZero()
}
