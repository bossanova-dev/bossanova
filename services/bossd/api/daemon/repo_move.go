package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"

	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/repomove"
)

// MoveRepo repairs the links between the checkout of a repo's origin at a new
// local path and its linked worktrees, then re-points the repo at it. The
// repair runs even when the path is unchanged, so a move can be re-run.
func (s *Server) MoveRepo(ctx context.Context, req *connect.Request[pb.MoveRepoRequest]) (*connect.Response[pb.MoveRepoResponse], error) {
	path, err := moveRepoPath(req.Msg)
	if err != nil {
		return nil, err
	}
	repo, err := s.repos.Get(ctx, req.Msg.Id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("repo not found: %s", req.Msg.Id))
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("get repo: %w", err))
	}
	checkout, err := s.checkMoveTarget(ctx, repo, path)
	if err != nil {
		return nil, err
	}

	previous := repo.LocalPath
	move := repomove.Move{From: previous, To: path, CommonDir: checkout.CommonDir}
	var sessions []*models.Session
	if path != previous {
		if sessions, err = s.sessions.List(ctx, repo.ID); err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("list sessions: %w", err))
		}
		if err := checkSessionWorktreesMoved(repo, move, sessions); err != nil {
			return nil, err
		}
		if err := checkNoStrandedWorktrees(ctx, move); err != nil {
			return nil, err
		}
	}

	report := repomove.RepairWorktreeLinks(move)
	var repointed []string
	if path != previous {
		// Sessions first: if the repo write then fails, a re-run still finds
		// the repo at its old path and finishes the move.
		if repointed, err = s.repointInPlaceSessions(ctx, sessions, previous, path); err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("re-point sessions: %w", err))
		}
		if repo, err = s.repos.Update(ctx, repo.ID, domain.UpdateRepoParams{LocalPath: &path}); err != nil {
			return nil, moveRepoUpdateError(err, path)
		}
		if s.requiredChecks != nil {
			s.requiredChecks.ForgetRepoPaths()
		}
	}

	for _, f := range report.Failures {
		s.logger.Warn().Str("repo", repo.ID).Str("worktree", f.WorktreePath).Str("reason", f.Reason).Msg("repo move: worktree link not repaired")
	}
	s.logger.Info().
		Str("repo", repo.ID).
		Str("previous_local_path", previous).
		Str("local_path", repo.LocalPath).
		Int("repaired_worktree_count", len(report.Repaired)).
		Int("failed_worktree_repair_count", len(report.Failures)).
		Int("repointed_session_count", len(repointed)).
		Msg("moved repo")

	failures := make([]*pb.WorktreeRepairFailure, len(report.Failures))
	for i, f := range report.Failures {
		failures[i] = &pb.WorktreeRepairFailure{WorktreePath: f.WorktreePath, Reason: f.Reason}
	}
	return connect.NewResponse(&pb.MoveRepoResponse{
		Repo:                  s.liveRepoToProto(repo),
		PreviousLocalPath:     previous,
		RepairedWorktreePaths: report.Repaired,
		FailedWorktreeRepairs: failures,
		RepointedSessionIds:   repointed,
	}), nil
}

func moveRepoPath(msg *pb.MoveRepoRequest) (string, error) {
	switch {
	case msg.Id == "":
		return "", connect.NewError(connect.CodeInvalidArgument, errors.New("id is required"))
	case msg.LocalPath == "":
		return "", connect.NewError(connect.CodeInvalidArgument, errors.New("local_path is required"))
	case !filepath.IsAbs(msg.LocalPath):
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("local_path must be absolute: %s", msg.LocalPath))
	}
	return filepath.Clean(msg.LocalPath), nil
}

// checkMoveTarget refuses a path that is not the top level of a main checkout
// of repo's origin, or that another repo is registered at.
func (s *Server) checkMoveTarget(ctx context.Context, repo *domain.Repo, path string) (repomove.Checkout, error) {
	info, err := os.Stat(path)
	if err != nil {
		return repomove.Checkout{}, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("path does not exist: %s", path))
	}
	if !info.IsDir() {
		return repomove.Checkout{}, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("path is not a directory: %s", path))
	}
	checkout, err := repomove.Inspect(ctx, path)
	if err != nil {
		return repomove.Checkout{}, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("%s is %w", path, err))
	}
	all, err := s.repos.List(ctx)
	if err != nil {
		return repomove.Checkout{}, connect.NewError(connect.CodeInternal, fmt.Errorf("list repos: %w", err))
	}
	for _, other := range all {
		if other.ID != repo.ID && filepath.Clean(other.LocalPath) == path {
			owner := other.ID
			if other.DisplayName != "" {
				owner += " (" + other.DisplayName + ")"
			}
			return repomove.Checkout{}, connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("%s is already registered as repo %s", path, owner))
		}
	}
	if !repomove.SameOrigin(repo.OriginURL, checkout.OriginURL) {
		return repomove.Checkout{}, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("the checkout at %s has origin %q, but repo %s has origin %q",
			path, domain.CloneURLWithoutCredentials(checkout.OriginURL), repo.ID, repo.OriginURL))
	}
	return checkout, nil
}

// checkSessionWorktreesMoved refuses a checkout that does not register the
// linked worktrees of repo's live sessions: a different clone of the same
// origin would leave those sessions on the old clone.
func checkSessionWorktreesMoved(repo *domain.Repo, move repomove.Move, sessions []*models.Session) error {
	var worktrees []string
	for _, sess := range sessions {
		if sess.ArchivedAt == nil && sess.WorktreePath != "" && filepath.Clean(sess.WorktreePath) != filepath.Clean(move.From) {
			worktrees = append(worktrees, sess.WorktreePath)
		}
	}
	missing := repomove.UnregisteredWorktrees(move, worktrees)
	if len(missing) == 0 {
		return nil
	}
	return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf(
		"the checkout at %s does not register the worktrees of repo %s's sessions (%s); move the original checkout from %s to %s instead, or archive those sessions",
		move.To, repo.ID, strings.Join(missing, ", "), move.From, move.To))
}

// checkNoStrandedWorktrees refuses a different clone while the checkout at
// the old path still has linked worktrees, which the move would orphan.
func checkNoStrandedWorktrees(ctx context.Context, move repomove.Move) error {
	stranded, err := repomove.StrandedWorktrees(ctx, move)
	if err != nil {
		return connect.NewError(connect.CodeInternal, fmt.Errorf("inspect the checkout at %s: %w", move.From, err))
	}
	if len(stranded) == 0 {
		return nil
	}
	return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf(
		"the checkout at %s is a different clone from the one at %s, which still has linked worktrees (%s); move the original checkout from %s to %s instead, or remove those worktrees",
		move.To, move.From, strings.Join(stranded, ", "), move.From, move.To))
}

// repointInPlaceSessions moves the sessions that run in the checkout itself
// rather than a linked worktree. Their stored worktree path equals the repo's
// path, which is how archive and resurrect tell them apart from worktrees.
func (s *Server) repointInPlaceSessions(ctx context.Context, sessions []*models.Session, from, to string) ([]string, error) {
	var ids []string
	for _, sess := range sessions {
		if sess.WorktreePath != from {
			continue
		}
		if _, err := s.sessions.Update(ctx, sess.ID, domain.UpdateSessionParams{WorktreePath: &to}); err != nil {
			return ids, fmt.Errorf("session %s: %w", sess.ID, err)
		}
		ids = append(ids, sess.ID)
	}
	return ids, nil
}

func moveRepoUpdateError(err error, path string) error {
	switch {
	case errors.Is(err, domain.ErrRepoLocalPathTaken):
		return connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("%s: %w", path, err))
	case errors.Is(err, domain.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, fmt.Errorf("repo not found: %w", err))
	default:
		return connect.NewError(connect.CodeInternal, fmt.Errorf("update repo: %w", err))
	}
}
