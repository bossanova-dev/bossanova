package prstate

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossd/internal/ghusage"
)

// Provider is the GitHub read surface Read needs. The daemon's shared GitHub
// provider satisfies it, so its webhook-invalidated read cache serves the
// reads.
type Provider interface {
	GetPRStatus(ctx context.Context, repoPath string, prID int) (*vcs.PRStatus, error)
	GetCheckSet(ctx context.Context, repoPath string, prID int) (vcs.CheckSet, error)
	VerifyPassedAtHead(ctx context.Context, repoPath, headSHA string) (bool, error)
	ListWorkflowRuns(ctx context.Context, repoPath, headSHA string) ([]vcs.WorkflowRun, error)
	ListDispatchedChecks(ctx context.Context, repoPath, headSHA string) ([]vcs.CheckResult, error)
	GetReviewComments(ctx context.Context, repoPath string, prID int) ([]vcs.ReviewComment, error)
}

// Options narrows one read.
type Options struct {
	// Fresh skips the read cache, so every read goes to GitHub and refreshes
	// the cache for later readers.
	Fresh bool
	// IncludeReviewComments adds the review comments read, the expensive one.
	IncludeReviewComments bool
	// IncludeWorkflowRuns reads the head's workflow runs whatever the verdict,
	// so a caller that judges the head by its own rules sees every run.
	IncludeWorkflowRuns bool
	// Label is the GitHub usage label the reads are attributed to; empty
	// means ghusage.LabelPRState.
	Label string
}

// Snapshot is one PR's state as read at ObservedAt.
type Snapshot struct {
	// Degraded marks a snapshot read through another quota while the primary refused.
	Degraded        bool
	Status          vcs.PRStatus
	Checks          []vcs.CheckResult
	HasBuildReceipt bool
	Verdict         vcs.CheckVerdict
	VerifyPhase     vcs.VerifyPhase
	// VerifyPassed confirms a candidate pass against statuses on Status.HeadSHA.
	VerifyPassed bool
	// RunsSettled is nil unless Verdict is green, so "not computed" differs
	// from "not settled". Runs are also read for cancelled workflow checks
	// or when IncludeWorkflowRuns is set.
	RunsSettled *bool
	// HeldRuns lists the head runs still in flight when RunsSettled is false.
	HeldRuns []HeldWorkflowRun
	// WorkflowRuns is every run the runs read returned for the head; RunsRead
	// says the read happened, so an empty list is a head with no run. Runs are
	// read for green verdicts, cancelled workflow checks, or IncludeWorkflowRuns.
	WorkflowRuns []vcs.WorkflowRun
	RunsRead     bool
	// ReviewComments is read only with Options.IncludeReviewComments.
	ReviewComments []vcs.ReviewComment
	ObservedAt     time.Time
}

// ErrNoStatus is returned when the provider answered a PR status read with
// nothing.
var ErrNoStatus = errors.New("provider returned no PR status")

// RequiredChecksSource resolves a repo reference to the repo's configured
// required-check policy. checkpolicy.Resolver implements it.
type RequiredChecksSource interface {
	RequiredChecks(ctx context.Context, repoRef string) vcs.RequiredChecks
}

// Reader reads PR state through a Provider.
type Reader struct {
	provider Provider
	required RequiredChecksSource // optional; nil requires no named checks
	now      func() time.Time
}

// NewReader returns a Reader over provider. A nil now uses the wall clock.
func NewReader(provider Provider, now func() time.Time) *Reader {
	if now == nil {
		now = time.Now
	}
	return &Reader{provider: provider, now: now}
}

// SetRequiredChecks wires the repo required-check policy, so a head whose
// required checks have not run reads not-requested rather than green, as the
// daemon's own checks_passed gates do. Must be called before the reader is
// shared. nil-safe.
func (r *Reader) SetRequiredChecks(src RequiredChecksSource) { r.required = src }

// requiredFor returns the check names repo requires on a PR into base.
func (r *Reader) requiredFor(ctx context.Context, repo, base string) []string {
	if r.required == nil {
		return nil
	}
	return r.required.RequiredChecks(ctx, repo).For(base)
}

// Read returns the state of repo#pr. Every provider read is attributed to
// opts.Label (the pr-state usage label by default) and, unless opts.Fresh, may
// be served from the read cache or joined to an identical read already in
// flight. Required reads return errors, except a quota-refused workflow-runs
// read returns a degraded snapshot with runs unread. An unavailable verify
// confirmation leaves VerifyPassed false while retaining the available snapshot.
func (r *Reader) Read(ctx context.Context, repo string, pr int, opts Options) (Snapshot, error) {
	label := opts.Label
	if label == "" {
		label = ghusage.LabelPRState
	}
	ctx = ghusage.WithLabel(ctx, label)
	if !opts.Fresh {
		ctx = vcs.WithCachedReads(ctx)
	}
	status, err := r.provider.GetPRStatus(ctx, repo, pr)
	if err != nil {
		return Snapshot{}, fmt.Errorf("get PR status %s#%d: %w", repo, pr, err)
	}
	if status == nil {
		return Snapshot{}, fmt.Errorf("get PR status %s#%d: %w", repo, pr, ErrNoStatus)
	}
	required := r.requiredFor(ctx, repo, status.BaseBranch)
	set, err := vcs.ReadCheckSetRequiring(ctx, checkSetProvider{r.provider}, repo, pr, status.HeadSHA, required)
	if err != nil {
		return Snapshot{}, fmt.Errorf("get check set %s#%d: %w", repo, pr, err)
	}
	rawChecks := set.Checks
	if set.RawChecks != nil {
		rawChecks = set.RawChecks
	}
	snap := Snapshot{
		Status:          *status,
		Degraded:        status.Degraded || set.Degraded,
		Checks:          rawChecks,
		HasBuildReceipt: set.HasBuildReceipt,
		VerifyPhase:     vcs.ClassifyVerify(set.Checks),
		WorkflowRuns:    set.WorkflowRuns,
		RunsRead:        set.RunsRead,
	}
	checks, err := checksForVerdict(repo, status.HeadSHA, set, &snap)
	if err != nil {
		return Snapshot{}, err
	}
	// apiversion-skip: boss pr state/wait and the skills toolbox ship with bossd
	// but may skew. Restoring a false cancellation failure or a missing dispatched
	// draft check verdict has no useful transform.
	// See docs/structure/contracts.md#skipping-a-bump-justify-it-in-the-diff.
	snap.Verdict = vcs.EvaluateChecksRequiring(status.HeadSHA, checks, nil, required)
	if set.DispatchedErr != nil && (snap.Verdict.IsGreen() || snap.Verdict.Reason == vcs.CheckVerdictReasonNotRequested) {
		snap.Verdict = vcs.EvaluateChecksRequiring(status.HeadSHA, checks, set.DispatchedErr, required)
	}
	if status.HeadSHA != "" && vcs.VerifyPassed(set.Checks) {
		confirmed, confirmErr := r.provider.VerifyPassedAtHead(ctx, repo, status.HeadSHA)
		snap.VerifyPassed = confirmErr == nil && confirmed
		if ctx.Err() != nil {
			return Snapshot{}, ctx.Err()
		}
	}
	if green := snap.Verdict.IsGreen(); green || opts.IncludeWorkflowRuns {
		if !snap.RunsRead {
			if err := r.readRuns(ctx, repo, &snap); err != nil {
				return Snapshot{}, err
			}
		}
		if green {
			held := HeldHeadRuns(status.HeadSHA, snap.WorkflowRuns)
			settled := snap.RunsRead && len(held) == 0
			snap.RunsSettled, snap.HeldRuns = &settled, held
		}
	}
	if opts.IncludeReviewComments {
		comments, err := r.provider.GetReviewComments(ctx, repo, pr)
		if err != nil {
			return Snapshot{}, fmt.Errorf("get review comments %s#%d: %w", repo, pr, err)
		}
		snap.ReviewComments = comments
	}
	snap.ObservedAt = r.now()
	return snap, nil
}

// checkSetProvider adapts Provider (which implements vcs.CheckSetReader,
// vcs.WorkflowRunLister, and vcs.DispatchedCheckLister) to
// vcs.CheckResultsReader for vcs.ReadCheckSetRequiring.
type checkSetProvider struct{ Provider }

func (p checkSetProvider) GetCheckResults(ctx context.Context, repoPath string, prID int) ([]vcs.CheckResult, error) {
	set, err := p.GetCheckSet(ctx, repoPath, prID)
	return set.Checks, err
}

func checksForVerdict(repo, headSHA string, set vcs.CheckSet, snap *Snapshot) ([]vcs.CheckResult, error) {
	checks := set.Checks
	if set.RunsErr != nil {
		if !vcs.IsRateLimited(set.RunsErr) {
			return nil, fmt.Errorf("list workflow runs %s@%s: %w", repo, headSHA, set.RunsErr)
		}
		snap.Degraded = true
		checks = pendingCancelledChecks(set.Checks)
	} else if headSHA == "" && vcs.HasCancelledWorkflowCheck(set.Checks) {
		checks = pendingCancelledChecks(set.Checks)
	}
	if set.DispatchedErr != nil && vcs.IsRateLimited(set.DispatchedErr) {
		snap.Degraded = true
	}
	return checks, nil
}

// pendingCancelledChecks keeps a cancellation pending until its replacement
// runs can be read (quota refusal or empty head). Raw results stay intact, and
// other failures still settle.
func pendingCancelledChecks(raw []vcs.CheckResult) []vcs.CheckResult {
	checks := slices.Clone(raw)
	for i := range checks {
		if vcs.HasCancelledWorkflowCheck(checks[i : i+1]) {
			checks[i].Status, checks[i].Conclusion = vcs.CheckStatusInProgress, nil
		}
	}
	return checks
}

// readRuns records the head's workflow runs or marks the snapshot degraded on
// a quota refusal. An empty head SHA cannot name its runs, so it is not read,
// and a green head with no read is never settled.
func (r *Reader) readRuns(ctx context.Context, repo string, snap *Snapshot) error {
	headSHA := snap.Status.HeadSHA
	if headSHA == "" {
		return nil
	}
	runs, err := r.provider.ListWorkflowRuns(ctx, repo, headSHA)
	if vcs.IsRateLimited(err) {
		snap.Degraded = true
		return nil
	}
	if err != nil {
		return fmt.Errorf("list workflow runs %s@%s: %w", repo, headSHA, err)
	}
	snap.WorkflowRuns, snap.RunsRead = runs, true
	return nil
}
