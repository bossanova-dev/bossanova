package server

// Requested archives (BOS-3090).
//
// Archiving keeps the branch but removes the worktree. A person or agent who
// asks for that is refused, before anything is stopped, when the removal would
// delete something no branch keeps, unless the request consented to it.

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/recurser/bossalib/archiverefusal"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

// requestedArchiveRefusal refuses a requested archive of a session whose
// worktree holds files that exist nowhere else, or cannot be checked.
func (s *Server) requestedArchiveRefusal(ctx context.Context, sessionID string) error {
	sess, err := s.sessions.Get(ctx, sessionID)
	if errors.Is(err, domain.ErrNotFound) || (err == nil && sess.ArchivedAt != nil) {
		// Nothing left to remove: ArchiveSessionAndNotify settles which.
		return nil
	}
	if err != nil {
		return fmt.Errorf("get session: %w", err)
	}
	return s.refuseLosingFiles(ctx, sess, pb.RefusedRemoval_REFUSED_REMOVAL_UNSPECIFIED)
}

// refuseLosingFiles refuses the archive or removal of sess when its worktree
// holds work that would be lost, or cannot be checked.
func (s *Server) refuseLosingFiles(ctx context.Context, sess *models.Session, removal pb.RefusedRemoval) error {
	hold, detail := s.archiveRisk(ctx, sess, true)
	if hold == models.AutoArchiveHoldNone {
		return nil
	}
	s.logger.Info().Str("session", sess.ID).Str("hold", string(hold)).Str("detail", detail).
		Str("removal", removal.String()).Msg("refused: the worktree holds files that exist nowhere else")
	return archiverefusal.NewRemovalError(
		&pb.ArchiveRefusal{Hold: autoArchiveHoldToProto(hold), Removal: removal}, "", detail, errArchiveHeld)
}

// archiveUnlessLosingFiles is the executor of an archive requested without
// consent to lose files.
func (s *Server) archiveUnlessLosingFiles(ctx context.Context, sessionID string) error {
	if err := s.requestedArchiveRefusal(ctx, sessionID); err != nil {
		return err
	}
	return s.ArchiveSessionAndNotify(ctx, sessionID)
}

// holdRequestedArchive shows why a requested archive did not run, where nobody
// may be left to answer it.
func (s *Server) holdRequestedArchive(ctx context.Context, sessionID string, hold pb.AutoArchiveHold) {
	s.archiveDeferral().requestedHolds.Store(sessionID, struct{}{})
	s.recordArchiveHold(ctx, sessionID, autoArchiveHoldFromProto(hold))
}

// isSessionChat reports whether agentSessionID is one of the session's chats.
func (s *Server) isSessionChat(ctx context.Context, sessionID, agentSessionID string) bool {
	if agentSessionID == "" || s.agentChats == nil {
		return false
	}
	chats, err := s.agentChats.ListBySession(ctx, sessionID)
	if err != nil {
		s.logger.Warn().Err(err).Str("session", sessionID).Msg("list chats for a refused archive")
		return false
	}
	return slices.ContainsFunc(chats, func(chat *domain.AgentChat) bool { return chat.AgentSessionID == agentSessionID })
}

// KeepsArchiveHold reports whether the session's hold came from a requested
// archive or an unattended removal (BOS-3091) that would still lose files, so
// the automatic rules, which drop the reasons they no longer want, leave it
// shown.
func (s *Server) KeepsArchiveHold(ctx context.Context, sessionID string) bool {
	_, requested := s.archiveDeferral().requestedHolds.Load(sessionID)
	sess, err := s.sessions.Get(ctx, sessionID)
	if err != nil {
		return requested && !errors.Is(err, domain.ErrNotFound)
	}
	if !requested && !sess.IsRemovalHeld {
		return false
	}
	if sess.ArchivedAt == nil {
		if hold, _ := s.archiveRisk(ctx, sess, true); hold != models.AutoArchiveHoldNone {
			s.recordArchiveHold(ctx, sessionID, hold)
			return true
		}
	}
	s.archiveDeferral().requestedHolds.Delete(sessionID)
	return false
}
