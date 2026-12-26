package server

// Requested removals (BOS-3091).
//
// Removing a live session, or a repository with live sessions, removes their
// worktrees. A person or agent who asks for that without consenting to lose
// files is refused, as for an archive (archive_consent.go), before anything is
// stopped. Both are asked again at the moment of each removal.

import (
	"context"

	"github.com/recurser/bossalib/archiverefusal"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
)

// removesWorktree reports whether removing sess's row also removes a worktree.
func (s *Server) removesWorktree(sess *models.Session) bool {
	return s.lifecycle != nil && sess.ArchivedAt == nil && sess.WorktreePath != ""
}

// sessionRemovalRefusal refuses removing a session whose worktree holds files
// that exist nowhere else, or cannot be checked.
func (s *Server) sessionRemovalRefusal(ctx context.Context, sess *models.Session) error {
	if !s.removesWorktree(sess) {
		return nil
	}
	return s.refuseLosingFiles(ctx, sess, pb.RefusedRemoval_REFUSED_REMOVAL_SESSION)
}

// repoRemovalRefusal checks every one of a repository's sessions and refuses
// when any worktree holds work, naming the first and counting the rest.
func (s *Server) repoRemovalRefusal(ctx context.Context, sessions []*models.Session) error {
	var (
		first  *models.Session
		hold   models.AutoArchiveHold
		detail string
		count  int32
	)
	for _, sess := range sessions {
		if !s.removesWorktree(sess) {
			continue
		}
		found, at := s.archiveRisk(ctx, sess, true)
		if found == models.AutoArchiveHoldNone {
			continue
		}
		s.logger.Info().Str("session", sess.ID).Str("hold", string(found)).Str("detail", at).
			Msg("repository removal refused: a worktree holds files that exist nowhere else")
		if count++; first == nil {
			first, hold, detail = sess, found, at
		}
	}
	if first == nil {
		return nil
	}
	name := first.Title
	if name == "" {
		name = first.ID
	}
	return archiverefusal.NewRemovalError(&pb.ArchiveRefusal{
		Hold:             autoArchiveHoldToProto(hold),
		Removal:          pb.RefusedRemoval_REFUSED_REMOVAL_REPOSITORY,
		HeldSessionCount: count,
	}, name, detail, errArchiveHeld)
}
