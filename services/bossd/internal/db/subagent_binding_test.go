package db

import (
	"context"
	"testing"

	"github.com/recurser/bossalib/models"
)

// TestSubagentBinding_SessionRoundTrip_Accounts_AC301514: a session's subagent
// binding persists at create, defaults to none, and its account only moves
// while the pool it names is still the session's.
func TestSubagentBinding_SessionRoundTrip_Accounts_AC301514(t *testing.T) {
	db := setupTestDB(t)
	repo := createTestRepo(t, NewRepoStore(db))
	store := NewSessionStore(db)
	ctx := context.Background()

	plain, err := store.Create(ctx, CreateSessionParams{RepoID: repo.ID, Title: "plain", WorktreePath: "/tmp/wt/p", BranchName: "p", BaseBranch: "main"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if got, _ := store.Get(ctx, plain.ID); got.SubagentBinding().IsSet() || got.SubagentAccountID != nil {
		t.Fatalf("a session without a pool reads back %+v", got.SubagentBinding())
	}

	bound, err := store.Create(ctx, CreateSessionParams{
		RepoID: repo.ID, Title: "bound", WorktreePath: "/tmp/wt/b", BranchName: "b", BaseBranch: "main",
		Subagent: models.SubagentBinding{Pool: "deepseek", AccountID: "ds-1", Model: "deepseek-chat"},
	})
	if err != nil {
		t.Fatalf("create bound: %v", err)
	}
	got, _ := store.Get(ctx, bound.ID)
	if want := (models.SubagentBinding{Pool: "deepseek", AccountID: "ds-1", Model: "deepseek-chat"}); got.SubagentBinding() != want {
		t.Fatalf("binding = %+v, want %+v", got.SubagentBinding(), want)
	}

	if ok, err := store.SetSubagentAgentAccountID(ctx, bound.ID, "deepseek", "ds-2"); err != nil || !ok {
		t.Fatalf("rotate within the pool: %v, %v", ok, err)
	}
	if ok, err := store.SetSubagentAgentAccountID(ctx, bound.ID, "zai", "zai-1"); err != nil || ok {
		t.Fatalf("a write naming another pool must be a no-op, got %v, %v", ok, err)
	}
	got, _ = store.Get(ctx, bound.ID)
	if got.SubagentAccountID == nil || *got.SubagentAccountID != "ds-2" || got.SubagentPool != "deepseek" {
		t.Fatalf("after rotation = %+v", got.SubagentBinding())
	}

	if err := store.SetSubagentBinding(ctx, bound.ID, models.SubagentBinding{}); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if got, _ = store.Get(ctx, bound.ID); got.SubagentBinding().IsSet() || got.SubagentAccountID != nil {
		t.Fatalf("cleared binding reads back %+v", got.SubagentBinding())
	}
}

// TestSubagentBinding_ChatInheritanceStates_Accounts_AC301514: a chat row tells
// "inherit the session's" (NULL) from "same pool as the main agent" (empty) from
// its own pool, and its pool-guarded account write cannot undo a rebind.
func TestSubagentBinding_ChatInheritanceStates_Accounts_AC301514(t *testing.T) {
	db := setupTestDB(t)
	repo := createTestRepo(t, NewRepoStore(db))
	sess, err := NewSessionStore(db).Create(context.Background(), CreateSessionParams{RepoID: repo.ID, Title: "s", WorktreePath: "/tmp/wt/c", BranchName: "c", BaseBranch: "main"})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	chats := NewAgentChatStore(db)
	ctx := context.Background()
	mk := func(id string, sub *models.SubagentBinding) {
		t.Helper()
		if _, err := chats.Create(ctx, CreateAgentChatParams{SessionID: sess.ID, AgentSessionID: id, Title: id, Subagent: sub}); err != nil {
			t.Fatalf("create chat %s: %v", id, err)
		}
	}
	mk("inherits", nil)
	mk("explicit-none", &models.SubagentBinding{})
	mk("own", &models.SubagentBinding{Pool: "zai", AccountID: "zai-1", Model: "glm-5.1"})

	inherits, _ := chats.GetByAgentSessionID(ctx, "inherits")
	if _, own := inherits.OwnSubagentBinding(); own {
		t.Fatal("a chat created without a subagent choice must inherit its session's")
	}
	none, _ := chats.GetByAgentSessionID(ctx, "explicit-none")
	if b, own := none.OwnSubagentBinding(); !own || b.IsSet() {
		t.Fatalf("an explicit empty choice = %+v own=%v, want own and unset", b, own)
	}
	own, _ := chats.GetByAgentSessionID(ctx, "own")
	if b, ok := own.OwnSubagentBinding(); !ok || b != (models.SubagentBinding{Pool: "zai", AccountID: "zai-1", Model: "glm-5.1"}) {
		t.Fatalf("own binding = %+v ok=%v", b, ok)
	}

	if ok, err := chats.SetSubagentAgentAccountID(ctx, "own", "zai", "zai-2"); err != nil || !ok {
		t.Fatalf("rotate within the pool: %v, %v", ok, err)
	}
	if ok, err := chats.SetSubagentAgentAccountID(ctx, "own", "deepseek", "ds-1"); err != nil || ok {
		t.Fatalf("a write naming another pool must be a no-op, got %v, %v", ok, err)
	}
	if ok, _ := chats.SetSubagentAgentAccountID(ctx, "inherits", "zai", "zai-2"); ok {
		t.Fatal("a chat with no own binding has no account to move")
	}

	if err := chats.SetSubagentBinding(ctx, "own", nil); err != nil {
		t.Fatalf("reset to inherit: %v", err)
	}
	own, _ = chats.GetByAgentSessionID(ctx, "own")
	if _, isOwn := own.OwnSubagentBinding(); isOwn {
		t.Fatal("nil binding must return the chat to inheriting")
	}
}
