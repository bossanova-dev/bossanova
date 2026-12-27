package server

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/domain"
)

// menuAgentClient reads a transcript and the question a pane's menu shows.
type menuAgentClient struct {
	transcriptAgentClient
	menu *pb.ChatQuestion
	read []string
	// holdsPrompt says a prompt has the terminal, whether or not menu reads it.
	holdsPrompt bool
}

func (c *menuAgentClient) HasQuestionPrompt(context.Context, *pb.HasQuestionPromptRequest) (*pb.HasQuestionPromptResponse, error) {
	return &pb.HasQuestionPromptResponse{HasPrompt: c.holdsPrompt, BlocksInput: c.holdsPrompt}, nil
}

func (c *menuAgentClient) ReadQuestionMenu(_ context.Context, req *pb.ReadQuestionMenuRequest) (*pb.ReadQuestionMenuResponse, error) {
	c.read = append(c.read, string(req.GetPaneContent()))
	return &pb.ReadQuestionMenuResponse{Question: c.menu}, nil
}

var pickColour = &pb.ChatQuestion{Id: "menu-colour", Text: "Pick a colour", Options: []string{"Red", "Green"}, IsAnswerable: true}

func readWithMenu(t *testing.T, recorded []*pb.ChatMessage, menu *pb.ChatQuestion, pane *fakeChatPane, activity bool) ([]*pb.ChatMessage, *menuAgentClient) {
	t.Helper()
	client := &menuAgentClient{
		transcriptAgentClient: transcriptAgentClient{resp: &pb.ReadTranscriptResponse{Messages: recorded, Exists: true}},
		menu:                  menu,
	}
	return readTranscriptWith(t, client, pane, activity), client
}

func readTranscriptWith(t *testing.T, client agent.RunnerClient, pane *fakeChatPane, activity bool) []*pb.ChatMessage {
	t.Helper()
	s := &Server{
		agentChats:   &chatStoreFake{chat: &domain.AgentChat{ID: "c1", AgentSessionID: "agent-1", SessionID: "s1", AgentName: "claude"}},
		sessions:     &sessionStoreFake{sess: &models.Session{ID: "s1", RepoID: "r1", WorktreePath: t.TempDir()}},
		agentClients: agent.NewClients(map[string]agent.RunnerClient{"claude": client}),
		chatTmux:     pane,
	}
	resp, err := s.GetChatTranscript(t.Context(), connect.NewRequest(&pb.GetChatTranscriptRequest{AgentSessionId: "agent-1", ShouldIncludeActivity: activity}))
	if err != nil {
		t.Fatalf("GetChatTranscript: %v", err)
	}
	return resp.Msg.GetMessages()
}

func TestGetChatTranscript_EndsOnTheQuestionTheMenuShows(t *testing.T) {
	recorded := []*pb.ChatMessage{{Role: "user", Kind: "text", Text: "pick one"}}
	got, client := readWithMenu(t, recorded, pickColour, &fakeChatPane{live: true, pane: "the menu"}, true)
	if len(got) != 2 {
		t.Fatalf("%d messages, want the transcript then the question", len(got))
	}
	last := got[1]
	if last.GetKind() != "question" || last.GetRole() != "assistant" || last.GetQuestion().GetId() != "menu-colour" {
		t.Fatalf("last message = %v, want the menu's question", last)
	}
	if len(client.read) != 1 || client.read[0] != "the menu" {
		t.Fatalf("read panes %q, want the chat's captured pane", client.read)
	}
}

func TestGetChatTranscript_LeavesTheTranscriptAloneWithoutAWaitingMenu(t *testing.T) {
	recorded := []*pb.ChatMessage{{Role: "user", Kind: "text", Text: "pick one"}}
	asked := []*pb.ChatMessage{recorded[0], {Role: "assistant", Kind: "question", Text: "Pick a colour", Question: pickColour}}
	cases := []struct {
		name     string
		recorded []*pb.ChatMessage
		menu     *pb.ChatQuestion
		pane     *fakeChatPane
		activity bool
		want     int
	}{
		{"no menu on screen", recorded, nil, &fakeChatPane{live: true}, true, 1},
		{"the chat is not running", recorded, pickColour, &fakeChatPane{live: false}, true, 1},
		{"a flat read", recorded, pickColour, &fakeChatPane{live: true}, false, 1},
		{"the transcript already ends on it", asked, pickColour, &fakeChatPane{live: true}, true, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := readWithMenu(t, tc.recorded, tc.menu, tc.pane, tc.activity)
			if len(got) != tc.want {
				t.Fatalf("%d messages, want %d", len(got), tc.want)
			}
		})
	}
}

func TestGetChatTranscript_TheMenuDecidesWhetherItsQuestionCanBeAnswered(t *testing.T) {
	recorded := []*pb.ChatMessage{
		{Role: "user", Kind: "text", Text: "pick one"},
		{Role: "assistant", Kind: "question", Text: "Pick a colour", Question: &pb.ChatQuestion{Id: "menu-colour", Text: "Pick a colour", Options: []string{"Red", "Green"}}},
	}
	got, _ := readWithMenu(t, recorded, pickColour, &fakeChatPane{live: true, pane: "the menu"}, true)
	if len(got) != 2 {
		t.Fatalf("%d messages, want the transcript's two", len(got))
	}
	if !got[1].GetQuestion().GetIsAnswerable() {
		t.Fatalf("last question = %v, want the menu's answerable reading", got[1].GetQuestion())
	}
}

func TestGetChatTranscript_ShowsThePromptWhenNoTranscriptWasFound_Chat_AC538502(t *testing.T) {
	client := &menuAgentClient{transcriptAgentClient: transcriptAgentClient{resp: &pb.ReadTranscriptResponse{}}, menu: pickColour}
	got := readTranscriptWith(t, client, &fakeChatPane{live: true, pane: "the menu"}, true)
	if len(got) != 1 || got[0].GetQuestion().GetId() != "menu-colour" {
		t.Fatalf("messages = %v, want the menu's question alone", got)
	}
}

func TestGetChatTranscript_ShowsAPromptNoReaderKnowsAsItsTerminalDrawsIt_Chat_AC538504(t *testing.T) {
	client := &menuAgentClient{transcriptAgentClient: transcriptAgentClient{resp: &pb.ReadTranscriptResponse{Exists: true}}, holdsPrompt: true}
	got := readTranscriptWith(t, client, &fakeChatPane{live: true, pane: "Trust this server?\n> Yes\n  No\n\n\n"}, true)
	if len(got) != 1 {
		t.Fatalf("messages = %v, want the prompt", got)
	}
	question := got[0].GetQuestion()
	if question.GetDetail() != "Trust this server?\n> Yes\n  No" || question.GetIsAnswerable() || !isUnreadPrompt(question) {
		t.Fatalf("question = %v, want the terminal's text, to be answered there", question)
	}
}
