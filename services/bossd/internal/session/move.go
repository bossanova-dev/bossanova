package session

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	"github.com/recurser/bossalib/models"
)

// ErrSessionMoving means the session is on its way to another computer, or
// there, so nothing may start or change it here.
var ErrSessionMoving = errors.New("this session is being moved to another computer")

// Moves knows the sessions that are on their way between computers.
type Moves interface {
	IsLeaving(ctx context.Context, sessionID string) bool
	// HoldsWorktree reports a worktree made for a session that has no row here
	// yet.
	HoldsWorktree(ctx context.Context, path string) bool
}

// SetSessionMoves keeps the lifecycle's hands off sessions that move. Call it
// before serving.
func (l *Lifecycle) SetSessionMoves(moves Moves) { l.sessionMoves = moves }

func (l *Lifecycle) isMoving(ctx context.Context, sessionID string) bool {
	return l.sessionMoves != nil && l.sessionMoves.IsLeaving(ctx, sessionID)
}

// checkStartable refuses an agent for a session that has no place here.
func (l *Lifecycle) checkStartable(ctx context.Context, sess *models.Session) error {
	if l.isMoving(ctx, sess.ID) {
		return grpcstatus.Error(codes.FailedPrecondition, ErrSessionMoving.Error())
	}
	if sess.WorktreePath == "" {
		return grpcstatus.Errorf(codes.FailedPrecondition, "session %s has no worktree path", sess.ID)
	}
	return nil
}

func (l *Lifecycle) isMovedWorktree(ctx context.Context, path string) bool {
	return l.sessionMoves != nil && l.sessionMoves.HoldsWorktree(ctx, path)
}

// RemoveMoved deletes a session that is on another computer now: its worktree,
// local branch and row. Its remote branch and pull request go on there. A quick
// chat has only the row.
func (l *Lifecycle) RemoveMoved(ctx context.Context, sess *models.Session) error {
	repo, err := l.repos.Get(ctx, sess.RepoID)
	if err != nil {
		return fmt.Errorf("get repo: %w", err)
	}
	if err := l.killAllChatTmuxSessions(ctx, sess.ID); err != nil {
		return err
	}
	// A quick chat works in the repository's own folder, which stays.
	if !sess.IsQuickChat && sess.WorktreePath != repo.LocalPath {
		if err := l.worktrees.Archive(ctx, repo.DisplayName, repo.WorktreeBaseDir, sess.WorktreePath); err != nil {
			return fmt.Errorf("remove worktree: %w", err)
		}
		if err := l.worktrees.DeleteLocalBranch(ctx, repo.LocalPath, sess.BranchName); err != nil {
			l.logger.Warn().Err(err).Str("session", sess.ID).Msg("delete the branch of a moved session failed; keeping it")
		}
	}
	if err := l.sessions.Delete(ctx, sess.ID); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}
