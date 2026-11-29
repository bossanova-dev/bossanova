package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/recurser/boss/internal/domain/rpc"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// chatTrashFake is a daemon whose one session holds one trashed chat.
type chatTrashFake struct {
	Client
	restored []string
}

const trashSessionID = "0123456789abcdef0123456789abcdef"

func (c *chatTrashFake) ListSessions(context.Context, *pb.ListSessionsRequest, rpc.SessionReadOptions) ([]*pb.Session, error) {
	return []*pb.Session{{Id: trashSessionID}}, nil
}

func (c *chatTrashFake) ListTrashedChats(_ context.Context, sessionID string) ([]*pb.AgentChat, error) {
	if sessionID != trashSessionID {
		return nil, nil
	}
	return []*pb.AgentChat{{
		AgentSessionId: "bin-chat", Title: "Old idea", AgentName: "claude",
		TrashedAt: timestamppb.New(time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)),
	}}, nil
}

func (c *chatTrashFake) RestoreChat(_ context.Context, sessionID, agentSessionID string) (*pb.AgentChat, error) {
	c.restored = append(c.restored, sessionID+"/"+agentSessionID)
	return &pb.AgentChat{SessionId: sessionID, AgentSessionId: agentSessionID}, nil
}

func runChatTrash(t *testing.T, c Client, args ...string) (string, error) {
	t.Helper()
	cmd := New(func(*cobra.Command) (Client, error) { return c, nil })
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(append([]string{"trash"}, args...))
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	err := cmd.Execute()
	return out.String(), err
}

func TestChatTrash_Sessions_AC289101_ListsTheSessionsTrashedChats(t *testing.T) {
	out, err := runChatTrash(t, &chatTrashFake{}, "ls", "01234567", "--json")
	if err != nil {
		t.Fatalf("trash ls: %v", err)
	}
	var env struct {
		SessionID string         `json:"session_id"`
		Chats     []chatTrashRow `json:"chats"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("--json output %q: %v", out, err)
	}
	if env.SessionID != trashSessionID || len(env.Chats) != 1 || env.Chats[0].AgentSessionID != "bin-chat" || env.Chats[0].TrashedAt != "2026-11-29T09:00:00Z" {
		t.Fatalf("envelope = %+v, want bin-chat trashed at 09:00 in %s", env, trashSessionID)
	}

	out, err = runChatTrash(t, &chatTrashFake{}, "ls", trashSessionID)
	if err != nil || !strings.Contains(out, "bin-chat") || !strings.Contains(out, "Old idea") {
		t.Fatalf("trash ls table = %q (err %v), want the trashed chat", out, err)
	}
}

func TestChatTrash_Sessions_AC289101_RestorePutsTheChatBackInItsSession(t *testing.T) {
	c := &chatTrashFake{}
	out, err := runChatTrash(t, c, "restore", "01234567", "bin-chat")
	if err != nil {
		t.Fatalf("trash restore: %v", err)
	}
	if len(c.restored) != 1 || c.restored[0] != trashSessionID+"/bin-chat" {
		t.Fatalf("restores = %v, want bin-chat into %s", c.restored, trashSessionID)
	}
	if !strings.Contains(out, "restored") {
		t.Fatalf("output = %q, want a restored line", out)
	}
}
