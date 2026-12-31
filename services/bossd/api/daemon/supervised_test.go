package server

import (
	"context"
	"fmt"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/recurser/bossalib/attention"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossalib/sessionreason"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/status"
)

// sessionsByID also reads one session, which the list fake does not.
type sessionsByID struct {
	sessionStore
	rows []*models.Session
}

func (f *sessionsByID) Get(_ context.Context, id string) (*models.Session, error) {
	for _, row := range f.rows {
		if row.ID == id {
			return row, nil
		}
	}
	return nil, domain.ErrNotFound
}

// On 31 Dec 2026 all eight sessions under Needs you were parts of one
// supervisor's work: five failed pushes and three conflicts that it settles.
func TestASupervisorsPartsDoNotNeedThePerson_Sessions_AC569401(t *testing.T) {
	const stopped = "The build stopped"
	for name, tc := range map[string]struct {
		status       pb.ChatStatus
		quiet        time.Duration
		change       func(part, parent *models.Session)
		isConflict   bool
		isDismissed  bool
		wantKind     pb.AttentionKind
		wantSentence string
	}{
		"at work":           {status: pb.ChatStatus_CHAT_STATUS_WORKING, wantKind: pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS, wantSentence: "SO Supervisor looks after this. Run blocked: " + stopped},
		"a conflict":        {status: pb.ChatStatus_CHAT_STATUS_WORKING, isConflict: true, wantKind: pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS},
		"quiet for an hour": {status: pb.ChatStatus_CHAT_STATUS_IDLE, quiet: time.Hour, wantKind: pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS},
		"quiet for three":   {status: pb.ChatStatus_CHAT_STATUS_IDLE, quiet: 3 * time.Hour, wantKind: pb.AttentionKind_ATTENTION_KIND_FIX, wantSentence: "Run blocked: " + stopped},
		"asking for three":  {status: pb.ChatStatus_CHAT_STATUS_QUESTION, quiet: 3 * time.Hour, wantKind: pb.AttentionKind_ATTENTION_KIND_FIX},
		"out of usage":      {status: pb.ChatStatus_CHAT_STATUS_LIMITED, quiet: 3 * time.Hour, wantKind: pb.AttentionKind_ATTENTION_KIND_FIX},
		"signed out": {status: pb.ChatStatus_CHAT_STATUS_WORKING, wantKind: pb.AttentionKind_ATTENTION_KIND_FIX, change: func(part, _ *models.Session) {
			reason := sessionreason.AgentAuthFailed()
			part.BlockedReason = &reason
		}},
		"stalled for three": {status: pb.ChatStatus_CHAT_STATUS_WORKING, quiet: 3 * time.Hour, wantKind: pb.AttentionKind_ATTENTION_KIND_FIX},
		"GitHub signed out": {status: pb.ChatStatus_CHAT_STATUS_WORKING, wantKind: pb.AttentionKind_ATTENTION_KIND_FIX, change: func(part, _ *models.Session) {
			reason := sessionreason.FinalizeFailure("pr_failed", fmt.Errorf("create PR: %w", vcs.ErrGitHubAuthUnavailable))
			part.BlockedReason = &reason
		}},
		"gh signed out": {status: pb.ChatStatus_CHAT_STATUS_WORKING, wantKind: pb.AttentionKind_ATTENTION_KIND_FIX, change: func(part, _ *models.Session) {
			reason := "finalize failed (pr_failed): mark PR ready: gh: Bad credentials (HTTP 401)"
			part.BlockedReason = &reason
		}},
		"another organization's": {status: pb.ChatStatus_CHAT_STATUS_WORKING, wantKind: pb.AttentionKind_ATTENTION_KIND_FIX, change: func(_, parent *models.Session) {
			parent.RepoID = "theirs"
		}},
		"dismissed": {status: pb.ChatStatus_CHAT_STATUS_WORKING, wantKind: pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS, isDismissed: true, change: func(part, _ *models.Session) {
			part.DismissedAlertKey = attention.BlockedStateAlertKey(part.State.String())
		}},
		"archived": {status: pb.ChatStatus_CHAT_STATUS_WORKING, wantKind: pb.AttentionKind_ATTENTION_KIND_FIX, change: func(_, parent *models.Session) {
			at := time.Now()
			parent.ArchivedAt = &at
		}},
		"no supervisor": {status: pb.ChatStatus_CHAT_STATUS_WORKING, wantKind: pb.AttentionKind_ATTENTION_KIND_FIX, change: func(part, _ *models.Session) {
			part.ParentSessionID = nil
		}},
	} {
		t.Run(name, func(t *testing.T) {
			n, parentID, reason := 7, "supervisor", stopped
			part := &models.Session{IsAutomationEnabled: true, ID: "part", RepoID: "r", State: machine.Blocked, PRNumber: &n, BlockedReason: &reason, ParentSessionID: &parentID}
			parent := &models.Session{IsAutomationEnabled: true, ID: parentID, RepoID: "r", Title: "SO Supervisor", IsOrchestrator: true, State: machine.ImplementingPlan}
			tracker := status.NewDisplayTracker()
			if tc.isConflict {
				part.State, part.BlockedReason = machine.ImplementingPlan, nil
				tracker.Set("part", vcs.DisplayInfo{Status: vcs.DisplayStatusConflict, HeadSHA: timelineHead})
			}
			if tc.change != nil {
				tc.change(part, parent)
			}
			srv := newListSessionsDisplayStatusTestServer([]*models.Session{part, parent}, nil, tracker, nil)
			srv.sessions = &sessionsByID{srv.sessions, []*models.Session{part, parent}}
			srv.agentChats = &chatsBySession{switchChatStoreFake{chats: []*domain.AgentChat{{SessionID: parentID, AgentSessionID: "lead"}}}}
			srv.chatStatus = status.NewTracker()
			at := time.Now().Add(-tc.quiet)
			srv.chatStatus.Update("lead", tc.status, at)
			srv.chatStatus.SetLiveness("lead", false, at, false)

			resp, err := srv.GetSession(t.Context(), connect.NewRequest(&pb.GetSessionRequest{Id: "part"}))
			if err != nil {
				t.Fatal(err)
			}
			got := resp.Msg.GetSession().GetAttention()
			if err := srv.refuseFixAttention(t.Context(), "part", n); (err != nil) != !tc.isDismissed {
				t.Errorf("merge = %v, want it refused for an open fault only", err)
			}
			if got.GetKind() != tc.wantKind || ((tc.wantSentence != "" || tc.isDismissed) && got.GetSentence() != tc.wantSentence) {
				t.Errorf("attention = %v, want %v %q", got, tc.wantKind, tc.wantSentence)
			}
		})
	}
}

// Nothing about the part changes when its orchestrator goes quiet, and its
// person hears of the fault only from an announcement.
func TestAPartIsAnnouncedWhenItsSupervisorGoesQuiet_Sessions_AC569401(t *testing.T) {
	h := newNestingHarness(t, nil, nil)
	parent := h.orchestrator(t, h.repo.ID, true)
	part := h.create(t, &pb.CreateSessionRequest{Title: "part", CreatorSessionId: &parent}).GetId()
	h.server.agentChats = &chatsBySession{switchChatStoreFake{chats: []*domain.AgentChat{{SessionID: parent, AgentSessionID: "lead"}}}}
	h.server.chatStatus = status.NewTracker()
	lastActive := func(ago time.Duration) {
		h.server.chatStatus.SetLiveness("lead", false, time.Now().Add(-ago), false)
	}

	lastActive(time.Hour)
	announced := h.server.announceMoved(t.Context(), nil)
	drain(h.updates)
	announced = h.server.announceMoved(t.Context(), announced)
	if got := drain(h.updates); len(got) != 0 {
		t.Fatalf("announced %v with nothing changed", got)
	}
	lastActive(3 * time.Hour)
	h.server.announceMoved(t.Context(), announced)
	if got := drain(h.updates); len(got) != 1 || got[0].GetId() != part {
		t.Errorf("announced %v, want the part", got)
	}
}
