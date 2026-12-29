package server

// Local branches of deleted sessions (BOS-3091). A branch is deleted with its
// session only when every commit on it also lives somewhere else.

import (
	"context"

	"github.com/recurser/bossalib/models"
)

// reapDeletedBranches deletes the local branches of one repository's deleted
// sessions, keeping each that holds a commit found nowhere else and each it
// cannot check. branches names what to consider; sessions are the deleted rows,
// which say which base branch and pull request each belonged to.
//
// Branches are checked and deleted one at a time, so two that hold each other's
// commits cannot both go.
func (s *Server) reapDeletedBranches(
	ctx context.Context, repo *models.Repo, branches []string, sessions []*models.Session,
) {
	for _, branch := range branches {
		if s.keepsDeletedBranch(ctx, repo, branch, sessions) {
			continue
		}
		if err := s.worktrees.ReapLocalBranches(ctx, repo.LocalPath, []string{branch}); err != nil {
			s.logger.Warn().Err(err).Str("repo", repo.LocalPath).Str("branch", branch).
				Msg("could not delete the local branch of a deleted session; it is left behind")
		}
	}
}

// keepsDeletedBranch reports whether branch must stay, and logs why.
func (s *Server) keepsDeletedBranch(
	ctx context.Context, repo *models.Repo, branch string, sessions []*models.Session,
) bool {
	event := func(err error, reason string) bool {
		s.logger.Info().Err(err).Str("repo", repo.LocalPath).Str("branch", branch).
			Msg("keeping the local branch of a deleted session: " + reason)
		return true
	}
	if branch == repo.DefaultBaseBranch {
		return event(nil, "it is the base branch")
	}
	for _, sess := range sessions {
		if branch == sess.BaseBranch {
			return event(nil, "it is the base branch")
		}
		if branch == sess.BranchName && sess.HasOwnClone {
			return event(nil, "the session had a clone of its own, so another tool uses this one")
		}
	}
	held, err := s.worktrees.BranchHoldsUnsharedCommits(ctx, repo.LocalPath, branch, nil)
	if held && err == nil {
		// A squash or rebase merge whose remote branch was deleted leaves no
		// remote ref reaching the commits; the pull request's head does.
		var published []string
		for _, sess := range sessions {
			if sess.BranchName == branch {
				published = append(published, s.publishedHeads(ctx, repo.OriginURL, sess)...)
			}
		}
		if len(published) > 0 {
			held, err = s.worktrees.BranchHoldsUnsharedCommits(ctx, repo.LocalPath, branch, published)
		}
	}
	switch {
	case err != nil:
		return event(err, "could not check its commits")
	case held:
		return event(nil, "it holds commits that are not anywhere else")
	}
	return false
}
