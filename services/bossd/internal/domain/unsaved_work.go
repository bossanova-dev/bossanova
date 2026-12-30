package domain

import (
	"context"
	"fmt"

	"github.com/recurser/bossalib/models"
)

// UnsavedKind says what in a worktree would be lost, or is at risk, if it were
// removed.
type UnsavedKind int

// The kinds of unsaved work, in the order they are reported.
const (
	UnsavedNone UnsavedKind = iota
	// UnsavedChanges is a change to a tracked file that is not committed.
	UnsavedChanges
	// UnsavedCommits is a commit no remote has.
	UnsavedCommits
	// UnsavedFiles is an untracked file, not ignored by git, that is kept
	// nowhere else.
	UnsavedFiles
	// UnsavedState is a locked worktree, an unfinished rebase, merge or
	// bisect, or an initialized submodule, none of which can be inspected
	// well enough to remove safely.
	UnsavedState
)

// UnsavedWork is the first thing found at risk. Path names it, relative to the
// worktree, when it is a file.
type UnsavedWork struct {
	Kind UnsavedKind
	Path string
}

// UnsavedWorkQuery names the worktree to inspect.
type UnsavedWorkQuery struct {
	// RepoPath is the repository's main checkout.
	RepoPath     string
	WorktreePath string
	Branch       string
	// DefaultBranch names the branch whose .boss-project.json says which
	// git-ignored paths a move to another computer leaves behind. Empty
	// names none.
	DefaultBranch string
	// SetupScript and ServeScript are the repository's stored settings, which
	// bossd copies into the worktree when they are shell strings.
	SetupScript string
	ServeScript string
	// PublishedSHAs are commits known to be on the remote although no
	// remote-tracking ref may reach them, such as a merged PR's head whose
	// branch has been deleted.
	PublishedSHAs []string
	// KeepsBranches says the removal leaves local branches in place, as a
	// requested archive and an unattended run's clean-up do. Only commits no
	// branch, tag or remote reaches (a detached HEAD's) then count, not commits
	// that are only unpushed.
	KeepsBranches bool
}

// UnsavedWorkFinder reports what removing a session's worktree would lose. An
// error means the answer is unknown.
type UnsavedWorkFinder func(context.Context, UnsavedWorkQuery) (UnsavedWork, error)

// NewUnsavedWorkQuery asks about the worktree at worktreePath and its branch.
// It is the one list of what a check reads from the repository's settings.
func NewUnsavedWorkQuery(repo *Repo, worktreePath, branch string) UnsavedWorkQuery {
	q := UnsavedWorkQuery{
		RepoPath: repo.LocalPath, WorktreePath: worktreePath, Branch: branch,
		DefaultBranch: repo.DefaultBaseBranch,
	}
	if repo.SetupScript != nil {
		q.SetupScript = *repo.SetupScript
	}
	if repo.ServeScript != nil {
		q.ServeScript = *repo.ServeScript
	}
	return q
}

// RemovalHold is why the worktree q names must not be removed, or none. A check
// that cannot answer holds. detail names the file at risk, or the error.
//
// published, when not nil, supplies commits known to be on the remote. It is
// asked only when the check finds commits no remote ref reaches.
func RemovalHold(
	ctx context.Context, find UnsavedWorkFinder, q UnsavedWorkQuery, published func() []string,
) (models.AutoArchiveHold, string) {
	// The repository's main checkout is never removed.
	if q.WorktreePath == "" || q.WorktreePath == q.RepoPath {
		return models.AutoArchiveHoldNone, ""
	}
	if find == nil {
		return models.AutoArchiveHoldCheckFailed, "no worktree check is wired"
	}
	work, err := find(ctx, q)
	if err == nil && work.Kind == UnsavedCommits && published != nil {
		if q.PublishedSHAs = published(); len(q.PublishedSHAs) > 0 {
			work, err = find(ctx, q)
		}
	}
	if err != nil {
		return models.AutoArchiveHoldCheckFailed, err.Error()
	}
	switch work.Kind {
	case UnsavedNone:
		return models.AutoArchiveHoldNone, ""
	case UnsavedChanges:
		return models.AutoArchiveHoldUncommittedChanges, work.Path
	case UnsavedCommits:
		return models.AutoArchiveHoldUnpushedCommits, work.Path
	case UnsavedFiles:
		return models.AutoArchiveHoldLocalFiles, work.Path
	case UnsavedState:
		return models.AutoArchiveHoldWorktreeState, work.Path
	default:
		return models.AutoArchiveHoldCheckFailed, fmt.Sprintf("unknown kind %d", work.Kind)
	}
}
