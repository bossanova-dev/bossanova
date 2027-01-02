package server

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

// senderChats is a store of the chat a test sends to and the one it comes from.
type senderChats struct {
	chatStoreFake
	other *domain.AgentChat
}

func (c *senderChats) GetByAgentSessionID(ctx context.Context, id string) (*domain.AgentChat, error) {
	if id == c.other.AgentSessionID {
		return c.other, nil
	}
	return c.chatStoreFake.GetByAgentSessionID(ctx, id)
}

// What another chat or a script sends says so in the pane, so that neither the
// agent nor the chat's readers take it for the person's.
func TestSendChatMessageNamesASenderThatIsNoPerson_Chat_AC572301(t *testing.T) {
	tests := []struct {
		name string
		req  *pb.SendChatMessageRequest
		want string
	}{
		{"a person", &pb.SendChatMessageRequest{Submit: true}, "checks are green"},
		{"another chat", &pb.SendChatMessageRequest{Submit: true, RequesterAgentSessionId: "agent-9"}, "Message from \"Cutover\" (chat agent-9):\n\nchecks are green"},
		{"a script of the chat itself", &pb.SendChatMessageRequest{Submit: true, RequesterAgentSessionId: "agent-1"}, "Message from a script of this chat:\n\nchecks are green"},
		{"a script of no known chat", &pb.SendChatMessageRequest{Submit: true, IsScript: true}, "Message from a script:\n\nchecks are green"},
		{"left in the composer for a person", &pb.SendChatMessageRequest{RequesterAgentSessionId: "agent-9"}, "checks are green"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pane := &fakeTmuxClient{available: true, hasSession: true}
			s := newSendMessageTestServer(t, nil, &models.Session{ID: "s1", RepoID: "r1", WorktreePath: t.TempDir()}, pane)
			s.agentChats = &senderChats{
				chatStoreFake: chatStoreFake{chat: &domain.AgentChat{ID: "c1", AgentSessionID: "agent-1", SessionID: "s1", Title: "Coordinator"}},
				other:         &domain.AgentChat{ID: "c9", AgentSessionID: "agent-9", SessionID: "s1", Title: "Cutover"},
			}
			tt.req.AgentSessionId, tt.req.Message = "agent-1", "checks are green"
			if _, err := s.SendChatMessage(t.Context(), connect.NewRequest(tt.req)); err != nil {
				t.Fatal(err)
			}
			if len(pane.sentMessages) != 1 || pane.sentMessages[0].text != tt.want {
				t.Errorf("typed %+v, want %q", pane.sentMessages, tt.want)
			}
		})
	}
}
