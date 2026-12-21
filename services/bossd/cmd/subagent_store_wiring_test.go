package main

import (
	"context"
	"testing"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/api/upstream"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/dbtest"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/status"
)

func derefPool(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

type noopRecomputer struct{}

func (noopRecomputer) Recompute(context.Context, string) error { return nil }

// daemonChatPort and lifecycleStores are the narrow views the daemon door and
// the session lifecycle take of the production stores: the chat port needs
// SetSubagentBinding, and the lifecycle commits a rotated subagent account on
// either row kind. A wrapper that drops them stops compiling here.
type daemonChatPort interface {
	SetSubagentBinding(context.Context, string, *models.SubagentBinding) error
}

var (
	_ daemonChatPort          = (*upstream.NotifyingAgentChatStore)(nil)
	_ db.ChatSubagentStore    = (*upstream.NotifyingAgentChatStore)(nil)
	_ db.SessionSubagentStore = (*status.RecomputingSessionStore)(nil)
)

// TestWiredStoresPersistSubagentBindings_Accounts_AC301514 builds the stores
// the way wireStores does (the notifying chat wrapper over the SQLite chat
// store, the recomputing decorator over the SQLite session store) and proves a
// chat created with a subagent pool keeps it, the daemon's switch path can
// rebind it, the lifecycle's pool-guarded rotation write reaches it, and each
// write is announced to the upstream stream.
func TestWiredStoresPersistSubagentBindings_Accounts_AC301514(t *testing.T) {
	database := dbtest.New(t)
	ctx := context.Background()
	repo, err := db.NewRepoStore(database).Create(ctx, db.CreateRepoParams{
		DisplayName: "r", LocalPath: "/tmp/r", OriginURL: "https://github.com/test/r.git",
		DefaultBaseBranch: "main", WorktreeBaseDir: "/tmp/wt",
	})
	if err != nil {
		t.Fatalf("create repo: %v", err)
	}
	sessions := status.NewRecomputingSessionStore(db.NewSessionStore(database), noopRecomputer{})
	chats := upstream.NewNotifyingAgentChatStore(db.NewAgentChatStore(database))
	var notified []string
	chats.OnChange = func(_ upstream.ChatChangeKind, c *domain.AgentChat) {
		notified = append(notified, derefPool(c.SubagentPool))
	}

	sess, err := sessions.Create(ctx, db.CreateSessionParams{
		RepoID: repo.ID, Title: "s", WorktreePath: "/tmp/wt/s", BranchName: "s", BaseBranch: "main",
		Subagent: models.SubagentBinding{Pool: "deepseek", AccountID: "ds-1", Model: "deepseek-chat"},
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if _, err := chats.Create(ctx, domain.CreateAgentChatParams{
		SessionID: sess.ID, AgentSessionID: "chat-1", Title: "c",
		Subagent: &models.SubagentBinding{Pool: "zai", AccountID: "zai-1", Model: "glm-5.1"},
	}); err != nil {
		t.Fatalf("create chat: %v", err)
	}
	got, err := chats.GetByAgentSessionID(ctx, "chat-1")
	if err != nil || derefPool(got.SubagentPool) != "zai" || got.SubagentModel != "glm-5.1" {
		t.Fatalf("chat created with subagent_pool reads back %+v, %v", got, err)
	}

	var port daemonChatPort = chats
	if err := port.SetSubagentBinding(ctx, "chat-1", &models.SubagentBinding{Pool: "deepseek", AccountID: "ds-2", Model: "deepseek-chat"}); err != nil {
		t.Fatalf("switch chat pool: %v", err)
	}
	if got, _ = chats.GetByAgentSessionID(ctx, "chat-1"); derefPool(got.SubagentPool) != "deepseek" {
		t.Fatalf("after switch chat pool = %q, want deepseek", derefPool(got.SubagentPool))
	}
	if n := len(notified); n == 0 || notified[n-1] != "deepseek" {
		t.Fatalf("the rebind was not announced upstream: %v", notified)
	}

	var chatRotation db.ChatSubagentStore = chats
	if ok, err := chatRotation.SetSubagentAgentAccountID(ctx, "chat-1", "deepseek", "ds-3"); err != nil || !ok {
		t.Fatalf("chat rotation within its pool: %v, %v", ok, err)
	}
	if ok, _ := chatRotation.SetSubagentAgentAccountID(ctx, "chat-1", "zai", "zai-9"); ok {
		t.Fatalf("a rotation naming another pool must write nothing")
	}
	if got, _ = chats.GetByAgentSessionID(ctx, "chat-1"); got.SubagentAccountID == nil || *got.SubagentAccountID != "ds-3" {
		t.Fatalf("chat subagent account = %v, want ds-3", got.SubagentAccountID)
	}

	var sessionRotation db.SessionSubagentStore = sessions
	if ok, err := sessionRotation.SetSubagentAgentAccountID(ctx, sess.ID, "deepseek", "ds-2"); err != nil || !ok {
		t.Fatalf("session rotation through the decorator: %v, %v", ok, err)
	}
	if s, _ := sessions.Get(ctx, sess.ID); s.SubagentAccountID == nil || *s.SubagentAccountID != "ds-2" {
		t.Fatalf("session subagent account = %v, want ds-2", s.SubagentAccountID)
	}
}
