package server

// Automatic archives (BOS-3063).
//
// Removing a worktree destroys every file git does not hold, so an archive that
// nobody asked for by hand first proves there is nothing to lose. An archive
// that was asked for has a looser rule of its own (archive_consent.go).

import (
	"context"
	"errors"
	"time"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"
)

// errArchiveHeld is what an automatic archive returns when it left the session
// alone. A manual request that joined it decides again for itself.
var errArchiveHeld = errors.New("automatic archive held")

// UnsavedWorkFinder is the check every removal of a worktree makes.
type UnsavedWorkFinder = domain.UnsavedWorkFinder

// autoArchiveRecordStore records why an automatic archive left a session alone,
// and when a person last spoke to one.
type autoArchiveRecordStore interface {
	RecordPersonReply(ctx context.Context, sessionID string, at time.Time) error
	SetHold(ctx context.Context, sessionID string, hold models.AutoArchiveHold) (bool, error)
}

// archiveUnlessAtRisk is the executor of every automatic archive: it archives
// only after finding nothing in the worktree that would be lost, and otherwise
// records the reason on the session and returns errArchiveHeld. A failed check
// holds too.
func (s *Server) archiveUnlessAtRisk(ctx context.Context, sessionID string) error {
	return s.archiveUnlessAtRiskRecording(ctx, sessionID, nil)
}

func (s *Server) archiveUnlessAtRiskRecording(ctx context.Context, sessionID string, record func(context.Context)) error {
	sess, err := s.sessions.Get(ctx, sessionID)
	if err != nil || sess.ArchivedAt != nil {
		// Gone or already archived: ArchiveSessionAndNotify settles which.
		return s.ArchiveSessionAndNotify(ctx, sessionID)
	}
	s.closeEndedPRTasks(ctx, sess)
	// The session already says what it waits for, so no hold is recorded. The
	// merged sweep and the archive rules ask again once the person has answered.
	if len(s.openHumanTasks(ctx, sessionID)) > 0 {
		return errArchiveHeld
	}
	hold, detail := s.automaticArchiveHold(ctx, sess)
	if hold != models.AutoArchiveHoldNone {
		// The merged sweep asks every minute, so only a new reason or path is
		// news. The first ask after a restart logs the path again.
		level, news := zerolog.DebugLevel, string(hold)+" "+detail
		isNewHold := s.recordArchiveHold(ctx, sessionID, hold)
		if logged, _ := s.loggedHolds.Swap(sessionID, news); isNewHold || logged != news {
			level = zerolog.InfoLevel
		}
		s.logger.WithLevel(level).Str("session", sessionID).Str("hold", string(hold)).Str("detail", detail).
			Msg("automatic archive skipped; the session stays")
		return errArchiveHeld
	}
	return s.archiveAndNotify(ctx, sessionID, record)
}

// automaticArchiveHold is what stops an automatic archive: work the worktree
// holds that the remote does not. Files git ignores never stop one.
func (s *Server) automaticArchiveHold(ctx context.Context, sess *models.Session) (models.AutoArchiveHold, string) {
	return s.archiveRisk(ctx, sess, false)
}

// archiveRisk inspects the session's worktree for what removing it would lose.
// keepsBranches asks only about what archiving itself destroys: commits on a
// branch survive it. detail names the file at risk, or the error.
func (s *Server) archiveRisk(ctx context.Context, sess *models.Session, keepsBranches bool) (models.AutoArchiveHold, string) {
	if sess.WorktreePath == "" {
		return models.AutoArchiveHoldNone, ""
	}
	repo, err := s.repos.Get(ctx, sess.RepoID)
	if err != nil {
		return models.AutoArchiveHoldCheckFailed, err.Error()
	}
	query := domain.NewUnsavedWorkQuery(repo, sess.WorktreePath, sess.BranchName)
	query.KeepsBranches = keepsBranches
	// Only commits no remote ref reaches need the provider's word for it.
	return domain.RemovalHold(ctx, s.findUnsavedWork, query, func() []string {
		return s.publishedHeads(ctx, repo.OriginURL, sess)
	})
}

// publishedHeadTTL spaces the PR reads for a session held for unpushed commits.
const publishedHeadTTL = 15 * time.Minute

type publishedHead struct {
	sha    string
	readAt time.Time
}

// publishedHeads are the PR heads GitHub holds for the session. A squash merge
// that deleted the branch leaves no remote-tracking ref reaching them. A failed
// read only excludes less, so it can hold an archive but never lose work.
func (s *Server) publishedHeads(ctx context.Context, originURL string, sess *models.Session) []string {
	if s.provider == nil || sess.PRNumber == nil {
		return nil
	}
	cached, _ := s.publishedHeadReads.Load(sess.ID)
	if head, ok := cached.(publishedHead); ok && time.Since(head.readAt) < publishedHeadTTL {
		return []string{head.sha}
	}
	pr, err := s.provider.GetPRStatus(ctx, originURL, *sess.PRNumber)
	if err != nil || pr == nil || pr.HeadSHA == "" {
		return nil
	}
	s.publishedHeadReads.Store(sess.ID, publishedHead{sha: pr.HeadSHA, readAt: time.Now()})
	return []string{pr.HeadSHA}
}

// recordArchiveHold reports whether the session's reason changed.
func (s *Server) recordArchiveHold(ctx context.Context, sessionID string, hold models.AutoArchiveHold) bool {
	if s.autoArchiveRecords == nil {
		return false
	}
	changed, err := s.autoArchiveRecords.SetHold(ctx, sessionID, hold)
	if err != nil {
		s.logger.Warn().Err(err).Str("session", sessionID).Msg("record automatic archive hold")
		return false
	}
	if changed {
		s.notifySessionUpdated(ctx, sessionID)
	}
	return changed
}

func (s *Server) notifySessionUpdated(ctx context.Context, sessionID string) {
	if s.onSessionUpdated == nil {
		return
	}
	sess, err := s.sessions.Get(ctx, sessionID)
	if err != nil {
		s.logger.Warn().Err(err).Str("session", sessionID).Msg("get session for update")
		return
	}
	s.onSessionUpdated(ctx, s.sessionProtoWithRepo(ctx, sess))
}
