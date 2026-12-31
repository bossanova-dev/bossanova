package vcs

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ErrRepoNotReady is returned when a repository does not have enough commit
// history to support pull request creation (e.g. the repo only contains an
// --allow-empty initial commit with no real content).
var ErrRepoNotReady = errors.New("repository is not ready for pull requests: push at least one commit with content before creating a session")

// ErrPRAlreadyExists is returned when the remote already has an open pull
// request for the requested head/base branch pair.
var ErrPRAlreadyExists = errors.New("pull request already exists")

// ErrGitHubAuthUnavailable is returned when the daemon's gh CLI could not
// authenticate to GitHub at all — it is logged out, or (the case this sentinel
// was added for) it cannot read its stored token and silently fell back to
// unauthenticated requests.
//
// It exists so the session layer can branch on a sentinel rather than on gh's
// error text: the provider owns the string signatures, and everything upstream
// tests it with errors.Is. It is deliberately distinct from a transient failure
// — an auth outage persists until an operator fixes credentials, and retrying it
// only burns budget while reporting the wrong cause.
var ErrGitHubAuthUnavailable = errors.New("the daemon's gh CLI could not authenticate to GitHub")

// gitHubAuthFragments are what GitHub and gh say, in lower case, to a request
// with no usable credentials.
var gitHubAuthFragments = []string{
	"http 401",
	"requires authentication",
	"bad credentials",
	// The anonymous rate limit. GitHub adds this sentence only when the request
	// carried no credentials; an authenticated one says "for user ID N".
	"authenticated requests get a higher rate limit",
	// gh's own logged-out banner.
	"to get started with github cli, please run",
}

// SaysGitHubAuthFailed reports whether text is GitHub or gh refusing a request
// for want of a sign-in.
func SaysGitHubAuthFailed(text string) bool {
	text = strings.ToLower(text)
	return slices.ContainsFunc(gitHubAuthFragments, func(f string) bool { return strings.Contains(text, f) })
}

// PRState represents the state of a pull/merge request.
type PRState int

const (
	PRStateOpen PRState = iota + 1
	PRStateClosed
	PRStateMerged
)

// CheckStatus represents the status of a CI check run.
type CheckStatus int

const (
	CheckStatusQueued CheckStatus = iota + 1
	CheckStatusInProgress
	CheckStatusCompleted
)

// CheckConclusion represents the conclusion of a completed CI check.
type CheckConclusion int

const (
	CheckConclusionSuccess CheckConclusion = iota + 1
	CheckConclusionFailure
	CheckConclusionNeutral
	CheckConclusionCancelled
	CheckConclusionSkipped
	CheckConclusionTimedOut
)

// ReviewState represents the state of a PR review.
type ReviewState int

const (
	ReviewStateUnspecified ReviewState = iota
	ReviewStateApproved
	ReviewStateChangesRequested
	ReviewStateCommented
	ReviewStateDismissed
	ReviewStateRequired
)

// MergeStateStatus represents GitHub's mergeStateStatus value for a PR.
type MergeStateStatus int

const (
	MergeStateStatusUnspecified MergeStateStatus = iota
	MergeStateStatusClean
	MergeStateStatusBlocked
	MergeStateStatusBehind
	MergeStateStatusDirty
	MergeStateStatusDraft
	MergeStateStatusHasHooks
	MergeStateStatusUnknown
	MergeStateStatusUnstable
)

// ConflictBlockKind classifies why a PR cannot currently be merged.
type ConflictBlockKind int

const (
	ConflictBlockNone ConflictBlockKind = iota
	ConflictBlockMerge
	ConflictBlockRebase
	ConflictBlockReviewRequired
	ConflictBlockUnstable
	ConflictBlockUnknown
)

func (k ConflictBlockKind) Repairable() bool {
	return k == ConflictBlockMerge || k == ConflictBlockRebase
}

// String returns a stable, human-readable label for the block kind. It is the
// single source of truth for rendering a ConflictBlockKind (e.g. in repair
// error messages), so callers must not maintain their own enum→string maps.
func (k ConflictBlockKind) String() string {
	switch k {
	case ConflictBlockNone:
		return "none"
	case ConflictBlockMerge:
		return "merge"
	case ConflictBlockRebase:
		return "rebase"
	case ConflictBlockReviewRequired:
		return "review-required"
	case ConflictBlockUnstable:
		return "unstable"
	case ConflictBlockUnknown:
		return "unknown"
	default:
		return fmt.Sprintf("unrecognized(%d)", int(k))
	}
}

// PRStatus represents the current status of a pull/merge request.
type PRStatus struct {
	// Degraded means another quota supplied the status while the primary quota refused.
	// ReviewDecisionState is unset; LatestReviewState comes from REST reviews alone.
	Degraded bool
	// PR size is refreshed by the PR fetch; ChangedFileCount zero means not yet read.
	AddedLineCount   int
	DeletedLineCount int
	ChangedFileCount int

	State               PRState
	Mergeable           *bool
	Rebaseable          *bool
	MergeStateStatus    MergeStateStatus
	Draft               bool
	Title               string
	Body                string
	HeadBranch          string
	BaseBranch          string
	HeadSHA             string
	LatestReviewState   ReviewState
	ReviewDecisionState ReviewState
	// IsCrossRepository marks a PR whose head branch lives in a fork, so
	// HeadBranch names a branch the base repository's origin does not have.
	IsCrossRepository bool
	// ClosedAt is when the PR was closed or merged; nil while it is open, or
	// when the provider did not say.
	ClosedAt *time.Time
}

// IsReviewRequiredBlock reports GitHub's "blocked only because approval is
// required" state. GitHub can mark these PRs rebaseable:false even though no
// code conflict exists.
func (pr *PRStatus) IsReviewRequiredBlock() bool {
	if pr == nil {
		return false
	}

	reviewState := pr.ReviewDecisionState
	if reviewState == ReviewStateUnspecified {
		reviewState = pr.LatestReviewState
	}

	return pr.Mergeable != nil &&
		*pr.Mergeable &&
		pr.MergeStateStatus == MergeStateStatusBlocked &&
		reviewState == ReviewStateRequired
}

// HasConflictBlock reports strategy-independent PR states that should trigger
// conflict repair.
func (pr *PRStatus) HasConflictBlock() bool {
	return pr.ConflictBlockKind(false) == ConflictBlockMerge
}

// HasRebaseConflictBlock reports PR states that only block rebase-and-merge.
func (pr *PRStatus) HasRebaseConflictBlock() bool {
	if pr == nil {
		return false
	}
	return pr.Rebaseable != nil && !*pr.Rebaseable && !pr.IsReviewRequiredBlock()
}

// ConflictBlockKind reports the PR block category after applying the repository
// merge strategy. Only repairable kinds should trigger conflict repair.
func (pr *PRStatus) ConflictBlockKind(rebaseStrategy bool) ConflictBlockKind {
	if pr == nil {
		return ConflictBlockNone
	}
	if pr.IsReviewRequiredBlock() {
		return ConflictBlockReviewRequired
	}
	if pr.MergeStateStatus == MergeStateStatusDirty {
		return ConflictBlockMerge
	}
	if pr.Mergeable != nil && !*pr.Mergeable {
		return ConflictBlockMerge
	}
	switch pr.MergeStateStatus {
	case MergeStateStatusUnstable, MergeStateStatusBlocked, MergeStateStatusHasHooks:
		return ConflictBlockUnstable
	case MergeStateStatusUnknown, MergeStateStatusUnspecified:
		if pr.Mergeable == nil {
			return ConflictBlockUnknown
		}
	case MergeStateStatusClean, MergeStateStatusBehind, MergeStateStatusDirty, MergeStateStatusDraft:
	}
	if rebaseStrategy && pr.HasRebaseConflictBlock() {
		return ConflictBlockRebase
	}
	return ConflictBlockNone
}

// CheckSet is the current PR head's checks and its build provenance receipt.
// The receipt is separate from Checks because it is not a CI gate.
type CheckSet struct {
	// Degraded means another quota supplied checks while the primary quota refused.
	Degraded bool
	Checks   []CheckResult
	// HasBuildReceipt is true only for a success boss/build status on the head.
	HasBuildReceipt bool
	// BuildReceiptSeen is true when any boss/build status, in any state, is on
	// the head. A receipt carrier must not post over an existing one.
	BuildReceiptSeen bool
	// ReceiptUnreviewed is true when the success receipt says no
	// review ran (ReviewDisabledReceipt).
	ReceiptUnreviewed bool
	// RawChecks holds the pre-reconciliation check slice (after any dispatched
	// check merge) when ReadCheckSet reconciled cancelled workflow checks. Nil
	// when no reconciliation ran.
	RawChecks []CheckResult
	// WorkflowRuns holds the head's workflow runs when ReadCheckSet listed them
	// to reconcile a cancelled workflow check. RunsRead distinguishes a
	// completed read (possibly empty) from no read; RunsErr records a listing
	// failure when a read was attempted.
	WorkflowRuns []WorkflowRun
	RunsRead     bool
	RunsErr      error
	// DispatchedRead reports that ReadCheckSetRequiring read workflow_dispatch
	// check runs for the head commit (possibly empty) and merged them into
	// Checks; DispatchedErr records a listing failure when that read was
	// attempted.
	DispatchedRead bool
	DispatchedErr  error
}

// CheckResult represents the result of a single CI check.
type CheckResult struct {
	ID     string
	Name   string
	Status CheckStatus
	// Unclassified means the provider could not classify the upstream status
	// string; verdict evaluation treats it as unknown, never as a pass.
	Unclassified bool
	Conclusion   *CheckConclusion
	// Description is the provider's free-text description of the check. For a
	// commit status it is the status description; ClassifyVerify reads it to
	// tell a live boss/verify claim from a park awaiting a human.
	Description string
	// Workflow is the Actions workflow the check belongs to; empty for a
	// commit status.
	Workflow string
}

// WorkflowRun is one GitHub Actions workflow run for a commit. Status is the
// provider's raw run status ("queued", "in_progress", "completed", ...); a run
// whose status is anything other than "completed" means the commit's check set
// may still be growing.
type WorkflowRun struct {
	Event      string
	Name       string
	Status     string
	Conclusion string
	HeadSHA    string
}

// ReviewComment represents a review comment on a PR.
type ReviewComment struct {
	Author string
	Body   string
	State  ReviewState
	Path   *string
	Line   *int
}

// PRComment is one PR conversation (issue) comment.
type PRComment struct {
	Body string
	// AuthorLogin and AuthorAssociation identify who wrote the comment; a
	// reader decides trust from them (IsTrustedReviewAuthor).
	AuthorLogin       string
	AuthorAssociation string
	// WrittenAt is when the body was last written: the comment's update
	// time, or its creation time when it was never edited.
	WrittenAt time.Time
	// CreatedAt is when the comment was first posted and ID is the forge's
	// comment id. A decision comment is dated by these, the id breaking a
	// tie, because editing an old decision does not make it the newest one.
	CreatedAt time.Time
	ID        int64
}

// SortPRCommentsNewestFirst orders comments most recently written first,
// keeping the read order of equal times. Every FindPRCommentsWithMarker
// implementation returns this order.
func SortPRCommentsNewestFirst(comments []PRComment) {
	slices.SortStableFunc(comments, func(a, b PRComment) int { return b.WrittenAt.Compare(a.WrittenAt) })
}

// CommitAuthor identifies a commit author or coauthor. Login can be empty for bots.
type CommitAuthor struct {
	Login string
	Email string
}

// PRSummary is a lightweight representation of a PR for listing.
type PRSummary struct {
	Number     int
	Title      string
	HeadBranch string
	// BaseBranch is the branch the PR merges into, where the listing reads it.
	BaseBranch    string
	State         PRState
	Author        string
	HeadSHA       string
	CommitAuthors []CommitAuthor
	// CommitAuthorsComplete is false when any commit or author window is truncated.
	CommitAuthorsComplete bool
	// IsConflicted is true only for a conclusive conflict in the list snapshot.
	IsConflicted bool
	// IsDraft is true when the PR is a draft, where the listing reads it.
	IsDraft bool
	// IsFromFork is true when the branch is in another repository.
	IsFromFork bool
	// CreatedAt and UpdatedAt are the provider's PR times; zero when unread.
	CreatedAt time.Time
	UpdatedAt time.Time
}

// CreatePROpts contains options for creating a new pull/merge request.
type CreatePROpts struct {
	RepoPath   string
	HeadBranch string
	BaseBranch string
	Title      string
	Body       string
	Draft      bool
}

// MergePROpts configures a merge. The zero value is today's behaviour.
type MergePROpts struct {
	Strategy        string // "merge" | "squash" | "rebase"; empty = "merge"
	ExpectedHeadSHA string // optional; when set the remote refuses unless the PR head equals it
	// Below are the open pull requests this one is stacked on that merge with
	// it, each only at its ExpectedHeadSHA. The merge is refused with a
	// StackedBelowError when another one is open below, and with
	// ErrStacksUnsupported when the remote does not hold them as one stack.
	Below []PinnedPR
}

// PinnedPR is a pull request at one exact commit.
type PinnedPR struct {
	Number          int
	ExpectedHeadSHA string
}

// NormalizeHeadSHA validates a full commit SHA used to pin a merge. It trims
// surrounding whitespace, accepts exactly 40 hex characters of either case,
// and returns the lowercase form. Abbreviated SHAs are rejected: a pin must
// name exactly one commit.
func NormalizeHeadSHA(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if len(s) != 40 {
		return "", false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return "", false
		}
	}
	return strings.ToLower(s), true
}

// PRInfo is the result of creating a pull/merge request.
type PRInfo struct {
	Number int
	URL    string
}

// ChecksOverall represents the aggregate status of all checks on a PR.
type ChecksOverall int

const (
	ChecksOverallPending ChecksOverall = iota + 1
	ChecksOverallPassed
	ChecksOverallFailed
)
