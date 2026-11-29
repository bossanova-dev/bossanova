package server

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/rs/zerolog"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/dbtest"
	"github.com/recurser/bossd/internal/status"
)

type chatTrashHarness struct {
	t         *testing.T
	srv       *Server
	sessionID string
	otherID   string
	ctx       context.Context
}

// newChatTrashHarness wires the real SQLite stores into a Server: two
// sessions, the first holding chats "keep" and "bin".
func newChatTrashHarness(t *testing.T) *chatTrashHarness {
	t.Helper()
	database := dbtest.New(t)
	ctx := context.Background()
	repos := db.NewRepoStore(database)
	sessions := db.NewSessionStore(database)
	chats := db.NewAgentChatStore(database)
	repo, err := repos.Create(ctx, db.CreateRepoParams{
		DisplayName: "test-repo", LocalPath: "/tmp/test-repo", OriginURL: "https://github.com/test/repo.git",
		DefaultBaseBranch: "main", WorktreeBaseDir: "/tmp/worktrees",
	})
	if err != nil {
		t.Fatalf("create repo: %v", err)
	}
	var ids []string
	for _, title := range []string{"one", "two"} {
		sess, err := sessions.Create(ctx, db.CreateSessionParams{
			RepoID: repo.ID, Title: title, WorktreePath: "/tmp/wt/" + title, BranchName: "feat/" + title, BaseBranch: "main",
		})
		if err != nil {
			t.Fatalf("create session: %v", err)
		}
		ids = append(ids, sess.ID)
	}
	for _, id := range []string{"keep", "bin"} {
		if _, err := chats.Create(ctx, db.CreateAgentChatParams{SessionID: ids[0], AgentSessionID: id, Title: id}); err != nil {
			t.Fatalf("create chat: %v", err)
		}
	}
	srv := New(Config{Repos: repos, Sessions: sessions, AgentChats: chats, ChatTrash: chats, Logger: zerolog.Nop()})
	srv.chatStatus = status.NewTracker()
	return &chatTrashHarness{t: t, srv: srv, sessionID: ids[0], otherID: ids[1], ctx: ctx}
}

func (h *chatTrashHarness) live() []string {
	h.t.Helper()
	resp, err := h.srv.ListChats(h.ctx, connect.NewRequest(&pb.ListChatsRequest{SessionId: h.sessionID}))
	if err != nil {
		h.t.Fatalf("ListChats: %v", err)
	}
	return protoChatIDs(resp.Msg.GetChats())
}

func (h *chatTrashHarness) trashed() []*pb.AgentChat {
	h.t.Helper()
	resp, err := h.srv.ListTrashedChats(h.ctx, connect.NewRequest(&pb.ListTrashedChatsRequest{SessionId: h.sessionID}))
	if err != nil {
		h.t.Fatalf("ListTrashedChats: %v", err)
	}
	return resp.Msg.GetChats()
}

func protoChatIDs(chats []*pb.AgentChat) []string {
	ids := make([]string, len(chats))
	for i, c := range chats {
		ids[i] = c.GetAgentSessionId()
	}
	return ids
}

// A user delete moves the chat to the trash, and restore puts it back into
// its session, through the RPCs every surface calls.
func TestChatTrash_Sessions_AC289101_DeleteThenRestoreRoundTrips(t *testing.T) {
	h := newChatTrashHarness(t)

	if _, err := h.srv.DeleteChat(h.ctx, connect.NewRequest(&pb.DeleteChatRequest{
		SessionId: h.sessionID, AgentSessionId: "bin", Reason: pb.DeleteChatRequest_DELETION_REASON_USER_REQUESTED,
	})); err != nil {
		t.Fatalf("DeleteChat: %v", err)
	}
	if live := h.live(); len(live) != 1 || live[0] != "keep" {
		t.Fatalf("live chats after delete = %v, want [keep]", live)
	}
	trashed := h.trashed()
	if len(trashed) != 1 || trashed[0].GetAgentSessionId() != "bin" || trashed[0].GetTrashedAt() == nil {
		t.Fatalf("trash after delete = %v, want bin with trashed_at", trashed)
	}

	resp, err := h.srv.RestoreChat(h.ctx, connect.NewRequest(&pb.RestoreChatRequest{SessionId: h.sessionID, AgentSessionId: "bin"}))
	if err != nil {
		t.Fatalf("RestoreChat: %v", err)
	}
	if got := resp.Msg.GetChat(); got.GetAgentSessionId() != "bin" || got.GetTrashedAt() != nil {
		t.Fatalf("restored chat = %v, want bin without trashed_at", got)
	}
	if live := h.live(); len(live) != 2 {
		t.Fatalf("live chats after restore = %v, want keep and bin", live)
	}
	if trashed := h.trashed(); len(trashed) != 0 {
		t.Fatalf("trash after restore = %v, want empty", protoChatIDs(trashed))
	}
}

// Restore only ever returns a chat to the session it was trashed from, and
// refuses a chat that is not in the trash.
func TestChatTrash_Sessions_AC289101_RestoreRefusesAnotherSessionOrALiveChat(t *testing.T) {
	h := newChatTrashHarness(t)
	if _, err := h.srv.DeleteChat(h.ctx, connect.NewRequest(&pb.DeleteChatRequest{AgentSessionId: "bin"})); err != nil {
		t.Fatalf("DeleteChat: %v", err)
	}

	for name, req := range map[string]*pb.RestoreChatRequest{
		"another session": {SessionId: h.otherID, AgentSessionId: "bin"},
		"a live chat":     {SessionId: h.sessionID, AgentSessionId: "keep"},
		"unknown session": {SessionId: "no-such-session", AgentSessionId: "bin"},
	} {
		if _, err := h.srv.RestoreChat(h.ctx, connect.NewRequest(req)); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("restore of %s = %v, want NotFound", name, err)
		}
	}
	if _, err := h.srv.RestoreChat(h.ctx, connect.NewRequest(&pb.RestoreChatRequest{SessionId: h.sessionID})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("restore without agent_session_id = %v, want InvalidArgument", err)
	}
	if trashed := h.trashed(); len(trashed) != 1 {
		t.Fatalf("trash after refused restores = %v, want bin", protoChatIDs(trashed))
	}
}

// A trashed chat keeps its row, so recording its id again collides with that
// row. RecordChat answers NotFound, which clients read as a deleted chat,
// rather than an Internal constraint error.
func TestChatTrash_Sessions_AC289101_RecordingATrashedChatIsNotFound(t *testing.T) {
	h := newChatTrashHarness(t)
	const id = "0199a3c1-7b2e-7d40-9c55-1a2b3c4d5e70"
	if _, err := h.srv.RecordChat(h.ctx, connect.NewRequest(&pb.RecordChatRequest{SessionId: h.sessionID, AgentSessionId: id})); err != nil {
		t.Fatalf("RecordChat: %v", err)
	}
	if _, err := h.srv.DeleteChat(h.ctx, connect.NewRequest(&pb.DeleteChatRequest{SessionId: h.sessionID, AgentSessionId: id})); err != nil {
		t.Fatalf("DeleteChat: %v", err)
	}
	_, err := h.srv.RecordChat(h.ctx, connect.NewRequest(&pb.RecordChatRequest{SessionId: h.sessionID, AgentSessionId: id}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("RecordChat of a trashed chat = %v, want NotFound", err)
	}
	if trashed := protoChatIDs(h.trashed()); len(trashed) != 1 || trashed[0] != id {
		t.Fatalf("trash after refused record = %v, want [%s]", trashed, id)
	}
}
