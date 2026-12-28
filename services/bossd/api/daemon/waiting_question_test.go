package server

import (
	"strings"
	"testing"
	"unicode/utf8"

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

func TestNoticeHumanTaskFitsANotificationAndSaysWhenItCutTheBody(t *testing.T) {
	task := domain.HumanTask{ID: "t1", SessionID: "s1", AgentSessionID: "c1", Title: "Which plan?", Body: "Short.", Options: []string{"Pro", "Free"}}
	if got := noticeHumanTask(task); got.GetBody() != "Short." || got.GetIsBodyCut() || len(got.GetOptions()) != 2 {
		t.Fatalf("notice = %v, want the task whole", got)
	}
	for name, body := range map[string]string{"latin": strings.Repeat("long ", 600), "wide": strings.Repeat("長い", 1000)} {
		task.Body = body
		got := noticeHumanTask(task)
		size := len(got.GetTitle()) + len(got.GetBody()) + len(strings.Join(got.GetOptions(), ""))
		if !got.GetIsBodyCut() || size > noticeTaskBytes || size < noticeTaskBytes-8 || !utf8.ValidString(got.GetBody()) || !strings.HasSuffix(got.GetBody(), "…") {
			t.Fatalf("%s: %d bytes, cut %v, ends %q", name, size, got.GetIsBodyCut(), got.GetBody()[len(got.GetBody())-6:])
		}
	}
	task.Options = []string{strings.Repeat("長", 120), strings.Repeat("長", 120), strings.Repeat("長", 120), strings.Repeat("長", 120), strings.Repeat("長", 120), strings.Repeat("長", 120), strings.Repeat("長", 120)}
	if got := noticeHumanTask(task); got.GetTitle() != "Which plan?" || got.GetBody() != "" || len(got.GetOptions()) != 0 || !got.GetIsBodyCut() {
		t.Fatalf("notice = %v, want the title alone where the answers do not fit", got)
	}
}
