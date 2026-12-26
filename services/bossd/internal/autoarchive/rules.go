// Package autoarchive archives sessions nobody is coming back to: one whose PR
// closed without merging, and one with no PR that has sat idle.
package autoarchive

import (
	"time"

	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

const (
	// PRClosedAfter is how long after its PR closed unmerged a session is
	// archived.
	PRClosedAfter = 24 * time.Hour
	// IdleAfter is how long a session with no PR may sit idle.
	IdleAfter = 7 * 24 * time.Hour
	// ReplyWindow is how long a reply from a person keeps a session.
	ReplyWindow = 30 * 24 * time.Hour
)

// candidate reports which rule could apply to the session on what its own row
// and its repository say, or no rule. isZeroOutput marks an unattended run
// whose archive deletes the row, which no rule may do.
func candidate(sess *models.Session, repo *domain.Repo, isZeroOutput bool, now time.Time) models.AutoArchiveReason {
	switch {
	case sess.ArchivedAt != nil, sess.IsOrchestrator, isZeroOutput:
		return models.AutoArchiveReasonNone
	// A restored session stays until someone archives it by hand, or the rule
	// that took it would take it again at the next tick.
	case sess.ResurrectedAt != nil:
		return models.AutoArchiveReasonNone
	case sess.State == machine.CreatingWorktree || sess.State == machine.StartingAgent:
		return models.AutoArchiveReasonNone
	case sess.IsAwaitingAnswer:
		return models.AutoArchiveReasonNone
	case within(sess.PersonRepliedAt, ReplyWindow, now), within(sess.ReplyTrackingStartedAt, ReplyWindow, now):
		return models.AutoArchiveReasonNone
	}
	if sess.PRNumber != nil || sess.PRURL != nil {
		if repo.ShouldArchiveSessionsAfterPRClose && sess.PRNumber != nil {
			return models.AutoArchiveReasonPRClosed
		}
		return models.AutoArchiveReasonNone
	}
	if repo.ShouldArchiveIdleSessions && now.Sub(idleSince(sess)) >= IdleAfter {
		return models.AutoArchiveReasonIdle
	}
	return models.AutoArchiveReasonNone
}

// idleSince is the newest sign of life the row holds.
func idleSince(sess *models.Session) time.Time {
	newest := sess.CreatedAt
	for _, at := range []*time.Time{sess.LastActiveAt, sess.PersonRepliedAt, sess.ReplyTrackingStartedAt} {
		if at != nil && at.After(newest) {
			newest = *at
		}
	}
	return newest
}

func within(at *time.Time, window time.Duration, now time.Time) bool {
	return at != nil && now.Sub(*at) < window
}
