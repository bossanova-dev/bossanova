package session

import (
	"context"

	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/evidence"
)

// EvidenceObserver receives each poll's view of a session's PR so the verify
// evidence summary for the current head can be kept (*evidence.Reader).
type EvidenceObserver interface {
	Observe(ctx context.Context, obs evidence.Observation)
	// Retain is called once per poll cycle with every session the cycle
	// listed, so state for archived and deleted sessions can be dropped.
	Retain(live map[string]struct{})
}

// SetEvidenceObserver wires the verify evidence reader. nil-safe: leaving it
// unset reads no evidence.
func (p *DisplayPoller) SetEvidenceObserver(o EvidenceObserver) {
	p.evidence = o
}

// observeEvidence reports one poll to the evidence observer. The verify stage
// holds the head only while the display status is NeedsHuman or Verifying, and
// has finished with it once a completed boss/verify status is on it; the
// observer uses both to decide when the head's evidence is worth re-reading.
// checks is nil where the poll read none (a draft PR); an ended PR is
// reported by settleEndedPR. A poll RefreshPRComments ran is a comment event.
func (p *DisplayPoller) observeEvidence(ctx context.Context, sessionID, repoPath string, prNumber int, prStatus *vcs.PRStatus, checks []vcs.CheckResult, info vcs.DisplayInfo) {
	if p.evidence == nil || prStatus == nil {
		return
	}
	p.evidence.Observe(ctx, evidence.Observation{
		SessionID:         sessionID,
		RepoPath:          repoPath,
		PRNumber:          prNumber,
		HeadSHA:           prStatus.HeadSHA,
		IsPROpen:          prStatus.State == vcs.PRStateOpen,
		IsVerifyActive:    info.Status == vcs.DisplayStatusNeedsHuman || info.Status == vcs.DisplayStatusVerifying,
		IsVerifyConcluded: hasConcludedVerify(checks),
		IsCommentEvent:    isCommentRefresh(ctx),
	})
}

// hasConcludedVerify reports whether checks carry a completed boss/verify
// status without a hold: the verify stage finished on the head (passed or failed).
func hasConcludedVerify(checks []vcs.CheckResult) bool {
	for _, c := range checks {
		if c.Name == vcs.VerifyStatusContext && c.Status == vcs.CheckStatusCompleted && !vcs.IsVerifyHold(c) {
			return true
		}
	}
	return false
}

// commentRefreshKey marks a refresh RefreshPRComments started.
type commentRefreshKey struct{}

// RefreshPRComments is RefreshPR for a PR conversation comment's webhook. Its
// evidence observations are comment events, so the evidence reader reads the
// head's comments within seconds even inside its refresh throttle: verify's
// page-bearing comment is the last of a burst, and no later poll may come.
func (p *DisplayPoller) RefreshPRComments(ctx context.Context, repoOriginURL string, prNumber int) error {
	return p.RefreshPR(context.WithValue(ctx, commentRefreshKey{}, true), repoOriginURL, prNumber)
}

func isCommentRefresh(ctx context.Context) bool {
	marked, _ := ctx.Value(commentRefreshKey{}).(bool)
	return marked
}

// observeRestoredEvidence reports, on the first cycle after start only, the
// head restore() brought back for a session whose poll failed, so the
// evidence reader reads every open PR's comments on that cycle rather than
// at the session's next successful poll, which for a parked session can be
// an hour away. A session with no restored head, or one that has ended, has
// nothing to report.
func (p *DisplayPoller) observeRestoredEvidence(ctx context.Context, repoOriginURL string, sess *models.Session) {
	if p.evidence == nil || p.cycled || sess.PRNumber == nil {
		return
	}
	entry := p.tracker.Get(sess.ID)
	if entry == nil || entry.HeadSHA == "" || isTerminalDisplayStatus(entry.Status) {
		return
	}
	p.evidence.Observe(ctx, evidence.Observation{
		SessionID:      sess.ID,
		RepoPath:       repoOriginURL,
		PRNumber:       *sess.PRNumber,
		HeadSHA:        entry.HeadSHA,
		IsPROpen:       true,
		IsVerifyActive: entry.Status == vcs.DisplayStatusNeedsHuman || entry.Status == vcs.DisplayStatusVerifying,
	})
}
