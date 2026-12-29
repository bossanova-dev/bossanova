package session

// Unattended removals (BOS-3091). When nobody is watching, a worktree that
// holds work which exists nowhere else is not removed: the session and its
// branch stay, and the session says why.

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/recurser/bossalib/models"

	gitpkg "github.com/recurser/bossd/internal/adapter/git"
	"github.com/recurser/bossd/internal/domain"
)

// removalHoldRecorder stores why an unattended removal kept a session.
type removalHoldRecorder interface {
	SetRemovalHold(ctx context.Context, sessionID string, hold models.AutoArchiveHold) (bool, error)
}

// SetRemovalHoldRecorder wires where the reason for a kept session is stored.
func (l *Lifecycle) SetRemovalHoldRecorder(recorder removalHoldRecorder) {
	l.removalHolds = recorder
}

// SetUnsavedWorkFinder replaces the check that reads a worktree, for a wiring
// whose worktrees are not on disk.
func (l *Lifecycle) SetUnsavedWorkFinder(find domain.UnsavedWorkFinder) {
	l.findUnsavedWork = find
}

func (l *Lifecycle) unsavedWorkFinder() domain.UnsavedWorkFinder {
	if l.findUnsavedWork != nil {
		return l.findUnsavedWork
	}
	return gitpkg.FindUnsavedWork
}

// unsavedWorkHold is why removing the worktree at path must not happen, or
// none. keepsBranches says the removal leaves branch in place.
func unsavedWorkHold(
	ctx context.Context, find domain.UnsavedWorkFinder, repo *models.Repo, path, branch string, keepsBranches bool,
) (models.AutoArchiveHold, string) {
	q := domain.NewUnsavedWorkQuery(repo, path, branch)
	q.KeepsBranches = keepsBranches
	return domain.RemovalHold(ctx, find, q, nil)
}

// holdRemoval logs why the session's worktree stays and records it on the
// session.
func (l *Lifecycle) holdRemoval(ctx context.Context, sessionID string, hold models.AutoArchiveHold, detail string) {
	l.logger.Info().Str("session", sessionID).Str("hold", string(hold)).Str("detail", detail).
		Msg("unattended removal skipped; the session stays")
	if l.removalHolds == nil {
		return
	}
	if _, err := l.removalHolds.SetRemovalHold(ctx, sessionID, hold); err != nil {
		l.logger.Warn().Err(err).Str("session", sessionID).Msg("record removal hold")
	}
}

// keepForUnsavedWork reports whether the session's worktree must stay, and
// when so records why. Its callers delete a branch only once the base branch
// holds its commits, so only the worktree's own work counts.
func (l *Lifecycle) keepForUnsavedWork(ctx context.Context, repo *models.Repo, session *models.Session) bool {
	hold, detail := unsavedWorkHold(ctx, l.unsavedWorkFinder(), repo, session.WorktreePath, session.BranchName, true)
	if hold == models.AutoArchiveHoldNone {
		return false
	}
	l.holdRemoval(ctx, session.ID, hold, detail)
	return true
}

// mayClearForCreate is the question a create asks before it removes a directory
// it did not make. keepsBranches says the create leaves branch where it is.
func (l *Lifecycle) mayClearForCreate(
	repo *models.Repo, branch string, keepsBranches bool,
) func(context.Context, string) error {
	return func(ctx context.Context, path string) error {
		hold, detail := unsavedWorkHold(ctx, l.unsavedWorkFinder(), repo, path, branch, keepsBranches)
		if hold == models.AutoArchiveHoldNone {
			return nil
		}
		l.logger.Warn().Str("worktree", path).Str("hold", string(hold)).Str("detail", detail).
			Msg("not clearing a directory with unsaved work")
		return gitpkg.ErrWorktreeHoldsWork
	}
}

// takenByOther asks whether another live session works at a path on a branch
// other than branch, as one that split its work does. When that cannot be read
// the path counts as taken: a second directory costs less than somebody's work.
func (l *Lifecycle) takenByOther(ctx context.Context, sessionID string, repo *models.Repo, branch string) func(string) bool {
	return func(path string) bool {
		sessions, err := l.sessions.ListActive(ctx, repo.ID)
		return err != nil || slices.ContainsFunc(sessions, func(other *models.Session) bool {
			return other.ID != sessionID && other.BranchName != branch && other.WorktreePath != "" &&
				filepath.Clean(other.WorktreePath) == filepath.Clean(path)
		})
	}
}

// preparedWorktreeHold is why purging a prepared worktree must not happen.
// reapsBranch says the purge also deletes its branch; a branch still where
// bossd left it holds no commit of anyone's.
func preparedWorktreeHold(
	ctx context.Context, find domain.UnsavedWorkFinder, repo *models.Repo, path string,
	marker *gitpkg.PreparedWorktreeMarker, reapsBranch bool,
) (models.AutoArchiveHold, string) {
	keepsBranches := !reapsBranch
	if !keepsBranches {
		head, err := gitpkg.PreparedWorktreeHead(ctx, path)
		keepsBranches = err == nil && head == marker.HeadSHA
	}
	return unsavedWorkHold(ctx, find, repo, path, marker.Branch, keepsBranches)
}

// adoptedWorktreeHold is why a failed create must not remove the session's
// worktree. A create's own new worktree holds only what bossd and the setup
// script wrote. A prepared one it reused sat on disk since an earlier attempt,
// and only a readable marker lets a create reuse one.
func adoptedWorktreeHold(
	ctx context.Context, find domain.UnsavedWorkFinder, repo *models.Repo, path string, reapsBranch bool,
) (hold models.AutoArchiveHold, detail string) {
	// The create's context may already be cancelled.
	_ = runCleanupStep(ctx, func(step context.Context) error {
		marker, err := gitpkg.ReadPreparedWorktreeMarker(step, path)
		if err != nil {
			return nil
		}
		hold, detail = preparedWorktreeHold(step, find, repo, path, marker, reapsBranch)
		return nil
	})
	return hold, detail
}

// retriesAsFreshCreate reports whether a failed checkout of an existing branch
// may be retried as a fresh create. A refusal to clear is final: the retry
// would meet the same directory. It never happens for somebody else's pull
// request: a fresh branch of that name would replace theirs with the first push.
func retriesAsFreshCreate(err error, session *models.Session) bool {
	return err != nil && !session.IsOpenedOutside && !errors.Is(err, gitpkg.ErrWorktreeHoldsWork)
}

// errLaunchLeftInPlace is the error a refused launch returns instead of
// rolling its worktree back, or nil to roll it back. A zero-output run is in
// the main checkout. A reused worktree with work stays: no agent has had a turn
// in one this call made, so only a reused one can hold more than bossd and the
// setup script wrote.
func (l *Lifecycle) errLaunchLeftInPlace(
	ctx context.Context, sessionID string, repo *models.Repo, result *gitpkg.CreateResult,
	isZeroOutput, reapsBranch bool, cause error,
) error {
	if isZeroOutput {
		return cause
	}
	hold, detail := adoptedWorktreeHold(ctx, l.unsavedWorkFinder(), repo, result.WorktreePath, reapsBranch)
	if hold == models.AutoArchiveHoldNone {
		return nil
	}
	l.holdRemoval(ctx, sessionID, hold, detail)
	return fmt.Errorf("%w; worktree kept at %q: %w", cause, result.WorktreePath, gitpkg.ErrWorktreeHoldsWork)
}

// strandedMayHoldWork reports whether anything besides bossd may have written
// to a stranded session's worktree: it had a chat, so an agent may have run, or
// it reused a prepared worktree.
func (l *Lifecycle) strandedMayHoldWork(ctx context.Context, session *models.Session) bool {
	if l.agentChats != nil {
		chats, err := l.agentChats.ListBySession(ctx, session.ID)
		if err != nil || len(chats) > 0 {
			return true
		}
	}
	_, err := gitpkg.ReadPreparedWorktreeMarker(ctx, session.WorktreePath)
	return err == nil
}

// keepExpiredKeptWorktree reports whether an expired prepared worktree must
// stay. It has no session row, so only the log says why, once per path.
func (l *Lifecycle) keepExpiredKeptWorktree(
	ctx context.Context, repo *models.Repo, path string, marker *gitpkg.PreparedWorktreeMarker,
) bool {
	hold, detail := preparedWorktreeHold(ctx, l.unsavedWorkFinder(), repo, path, marker, marker.IsBranchCreated)
	if hold == models.AutoArchiveHoldNone {
		return false
	}
	if _, logged := l.loggedKeptHolds.LoadOrStore(path, struct{}{}); !logged {
		l.logger.Info().Str("worktree", path).Str("hold", string(hold)).Str("detail", detail).
			Msg("expired prepared worktree holds work; not purged")
	}
	return true
}

// stopHeadlessRun stops the session's headless agent run, if one is live. It
// routes by the primary chat's provider (BOS-381) so a chat switched to another
// agent is still stopped.
func (l *Lifecycle) stopHeadlessRun(ctx context.Context, session *models.Session) {
	if session.AgentSessionID == nil || l.agentRunner == nil {
		return
	}
	stopSess := l.effectiveSpawnSession(ctx, session)
	if !l.agentRunner.IsRunningByAgent(stopSess.AgentName, *session.AgentSessionID) {
		return
	}
	if err := l.agentRunner.StopByAgent(ctx, stopSess.AgentName, *session.AgentSessionID); err != nil {
		l.logger.Warn().Err(err).
			Str("session", session.ID).
			Msg("failed to stop claude process")
	}
}

// hardDeleteSession removes an unattended run's worktree and session row,
// shared by the zero-output, no-changes and no-GitHub-origin cron paths. It
// removes neither and reports kept when the worktree holds work that exists
// nowhere else, or the check cannot answer. On an error the caller demotes the
// outcome to cleanup_failed and the row is preserved.
//
// The worktree guard (WorktreePath != "" && != repo.LocalPath) is applied here
// so every caller gets identical protection. finalizeNoChanges is not
// cron-gated — since the headless-completion path routes non-cron `--detach`
// runs through FinalizeSession, a clean-worktree interactive session reaches it
// too (which is why the draft-PR stop below is load-bearing).
func (l *Lifecycle) hardDeleteSession(ctx context.Context, session *models.Session, repo *models.Repo) (kept bool, err error) {
	// Before anything is stopped, so a kept session stays as it was.
	if l.keepForUnsavedWork(ctx, repo, session) {
		return true, nil
	}

	// Load-bearing, not defensive (BOS-540): a non-cron `--detach` run has
	// DeferPR=false and therefore a background draft-PR step in flight. Without
	// this the step would go on to push the branch and open a PR for a session
	// this function has just deleted.
	l.StopBackgroundDraftPR(ctx, session.ID)
	// Re-read after the join, as ArchiveSession and RemoveSession do: the step
	// can correct a drifted BranchName on its way out, and the reap below is
	// unconditional, so a stale name would delete nothing and leak the real
	// branch.
	if fresh, freshErr := l.sessions.Get(ctx, session.ID); freshErr == nil {
		session = fresh
	}
	removesWorktree := session.WorktreePath != "" && session.WorktreePath != repo.LocalPath

	// Stop whatever could still write before the worktree is looked at again.
	if removesWorktree {
		l.stopHeadlessRun(ctx, session)
	}
	// The per-chat tmux sessions go BEFORE the session row: agent_chats.session_id
	// has ON DELETE CASCADE, so once the row is gone we lose the
	// tmux_session_name needed to find and kill the tmux session — leaving a
	// stranded `claude` process with no DB pointer back to it.
	_ = l.killAllChatTmuxSessions(ctx, session.ID)

	if removesWorktree {
		// Asked again at the moment of removal.
		if l.keepForUnsavedWork(ctx, repo, session) {
			return true, nil
		}
		// Strict on ErrPathOutsideBase too, unlike ArchiveSession. This path
		// DELETES the session row, which is the only record of a directory
		// left outside the managed base; tolerating the refusal would orphan
		// it untracked. Failing keeps the row (cleanup_failed → Blocked) for
		// the operator, who can still archive it — ArchiveSession tolerates
		// the refusal because it keeps its row.
		if err := l.worktrees.Archive(ctx, repo.DisplayName, repo.WorktreeBaseDir, session.WorktreePath); err != nil {
			return false, fmt.Errorf("archive worktree: %w", err)
		}

		// BOS-424: reap the session's LOCAL branch on hard-delete, regardless of
		// repo.CanAutoDeleteBranches. A no-change cron run is hard-deleted here
		// (finalizeNoChanges), never through ArchiveSession, so BOS-180's reap
		// never runs and the orphaned cron-* branch leaks. The session row is
		// already being deleted — there is nothing to resurrect — so reap it
		// unconditionally. The BranchSafeToDelete guard inside reapSafeLocalBranch
		// still protects the shared commits-no-origin caller: an unmerged branch
		// (commits ahead of base) reads as not-safe and is kept. Best-effort:
		// the worktree is already gone, so a delete failure must not fail the
		// hard-delete (outcome stays deleted_no_changes).
		l.reapSafeLocalBranch(ctx, session.ID, repo, session)
	}

	if err := l.sessions.Delete(ctx, session.ID); err != nil {
		return false, fmt.Errorf("delete session: %w", err)
	}
	if l.sessionDeletedNotifier != nil {
		l.sessionDeletedNotifier(ctx, session.ID)
	}
	return false, nil
}
