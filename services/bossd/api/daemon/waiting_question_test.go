package server

import (
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/domain"
)

func TestWaitingQuestionFitsANotificationAndSaysWhenItCutACommand(t *testing.T) {
	command := strings.Repeat("long ", 200)
	client := &menuAgentClient{
		transcriptAgentClient: transcriptAgentClient{resp: &pb.ReadTranscriptResponse{Exists: true, Messages: []*pb.ChatMessage{{Role: "user", Kind: "text", Text: "go"}}}},
		menu:                  &pb.ChatQuestion{Id: "q", Text: "Do you want to proceed?", Kind: "permission", Options: []string{"Yes", "No"}, Detail: command, IsAnswerable: true},
	}
	s := &Server{
		agentChats:   &chatStoreFake{chat: &domain.AgentChat{ID: "c1", AgentSessionID: "agent-1", SessionID: "s1", AgentName: "claude"}},
		sessions:     &sessionStoreFake{sess: &models.Session{ID: "s1", RepoID: "r1", WorktreePath: t.TempDir()}},
		agentClients: agent.NewClients(map[string]agent.RunnerClient{"claude": client}),
		chatTmux:     &fakeChatPane{live: true, pane: "the menu"},
	}
	got := s.WaitingQuestion(t.Context(), "s1", "agent-1")
	if got.GetId() != "q" || len(got.GetOptions()) != 2 || len([]rune(got.GetDetail())) != noticeDetailLimit || !got.GetIsDetailTruncated() {
		t.Fatalf("question = %v", got)
	}
	client.menu = nil
	if got := s.WaitingQuestion(t.Context(), "s1", "agent-1"); got != nil {
		t.Fatalf("question = %v once it was answered, want none", got)
	}
}
