package server

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/recurser/bossalib/attention"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossalib/sessionreason"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/domain/resumepolicy"
)

// supervisorQuiet is how long the orchestrator that started a session may be
// quiet before the session's faults are the person's again.
const supervisorQuiet = 2 * time.Hour

// signInMarkers are what bossd and git say when they have no usable sign-in.
var signInMarkers = []string{vcs.ErrGitHubAuthUnavailable.Error(), "Authentication failed for", "could not read Username", "Permission denied (publickey)"}

type ownFaultsKey struct{}

// withOwnFaults makes a session's attention name its fault whoever looks after
// it: a merge has to stop at one either way.
func withOwnFaults(ctx context.Context) context.Context {
	return context.WithValue(ctx, ownFaultsKey{}, true)
}

// hydrateSupervised leaves a fault to the orchestrator session that started this
// one: it hands out the work, reads its reports and settles conflicts between its
// parts, so an alert would only send the person to look at work under way. What
// an agent asks the person, and what only a person can mend, still reach them.
func (s *Server) hydrateSupervised(ctx context.Context, row *models.Session, in *attention.Input) {
	if in.Fix == nil || in.Fix.AlertKey == in.DismissedAlertKey || ctx.Value(ownFaultsKey{}) != nil || onlyAPersonMends(row, in.Fix.AlertKey) {
		return
	}
	parent := s.supervisor(ctx, row)
	if parent == nil {
		return
	}
	in.Supervised = attention.SupervisedSentence(parent.Title, in.Fix.Sentence)
}

// supervisor is the orchestrator session that started row and still looks after
// it, or nil. RunNesting announces a session whose answer here changed.
func (s *Server) supervisor(ctx context.Context, row *models.Session) *models.Session {
	if row.ParentSessionID == nil {
		return nil
	}
	parent, err := s.sessions.Get(ctx, *row.ParentSessionID)
	if err != nil || parent == nil || !parent.IsOrchestrator || parent.ArchivedAt != nil || !s.sharesOrganization(ctx, parent, row) || !s.isSupervising(ctx, parent) {
		return nil
	}
	return parent
}

// onlyAPersonMends reports whether a fault is a sign-in, of the agent or of git
// and GitHub, or a full disk.
func onlyAPersonMends(row *models.Session, alertKey string) bool {
	switch alertKey {
	case attention.AuthWedgeAlertKey,
		resumepolicy.AlertKey(resumepolicy.FailureAuthExpired),
		resumepolicy.AlertKey(resumepolicy.FailureTokenRevoked),
		resumepolicy.AlertKey(resumepolicy.FailureDiskFull):
		return true
	}
	if alertKey != attention.BlockedStateAlertKey(row.State.String()) || row.BlockedReason == nil {
		return false
	}
	reason := *row.BlockedReason
	return resumepolicy.OutOfReach(resumepolicy.ClassifyFailure("", reason, sessionreason.IsAgentAuthFailed(&reason))) ||
		sessionreason.IsDraftPRCreationAuthFailure(&reason) || vcs.SaysGitHubAuthFailed(reason) ||
		slices.ContainsFunc(signInMarkers, func(marker string) bool { return strings.Contains(reason, marker) })
}

// sharesOrganization is checked on every read, as for nesting: the link to a
// parent is recorded without it, and the sentence holds the parent's title.
func (s *Server) sharesOrganization(ctx context.Context, a, b *models.Session) bool {
	return a.RepoID == b.RepoID || (s.nesting != nil && s.nesting.SameOrganization != nil && s.nesting.SameOrganization(ctx, a.RepoID, b.RepoID))
}

// isSupervising reports whether a chat of parent did something not long ago. What
// it reads as now does not count: a chat that hangs can still read as working.
func (s *Server) isSupervising(ctx context.Context, parent *models.Session) bool {
	if s.agentChats == nil {
		return false
	}
	chats, err := s.agentChats.ListBySession(ctx, parent.ID)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(chats, func(chat *domain.AgentChat) bool {
		return time.Since(s.chatLastActive(ctx, parent, chat)) < supervisorQuiet
	})
}
