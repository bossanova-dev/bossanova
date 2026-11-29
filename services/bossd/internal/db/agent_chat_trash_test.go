package db

import (
	"context"
	"errors"
	"testing"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

// seedTrashChats creates a session holding the named chats.
func seedTrashChats(t *testing.T, chats *SQLiteAgentChatStore, sessionID string, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if _, err := chats.Create(context.Background(), CreateAgentChatParams{SessionID: sessionID, AgentSessionID: id, Title: id}); err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
	}
}

func chatIDs(chats []*domain.AgentChat) []string {
	ids := make([]string, len(chats))
	for i, c := range chats {
		ids[i] = c.AgentSessionID
	}
	return ids
}

// A trashed chat is gone from every live read and every live write, and only
// the trash read returns it.
func TestAgentChatStoreTrashHidesTheChatFromLiveReadsAndWrites(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	sessionID := seedChatSession(t, db)
	chats := NewAgentChatStore(db)
	seedTrashChats(t, chats, sessionID, "keep", "bin")
	pane := "boss-x-bin"
	if err := chats.UpdateTmuxSessionName(ctx, "bin", &pane); err != nil {
		t.Fatalf("point at pane: %v", err)
	}

	if err := chats.MarkTrashed(ctx, "bin"); err != nil {
		t.Fatalf("trash: %v", err)
	}

	if _, err := chats.GetByAgentSessionID(ctx, "bin"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("get trashed chat = %v, want domain.ErrNotFound", err)
	}
	live, err := chats.ListBySession(ctx, sessionID)
	if err != nil || len(live) != 1 || live[0].AgentSessionID != "keep" {
		t.Fatalf("live chats = %v (err %v), want only keep", chatIDs(live), err)
	}
	bySession, err := chats.ListBySessions(ctx, []string{sessionID})
	if err != nil || len(bySession[sessionID]) != 1 {
		t.Fatalf("live chats by session = %v (err %v), want only keep", chatIDs(bySession[sessionID]), err)
	}
	routable, err := chats.ListRoutableChats(ctx)
	if err != nil || len(routable) != 1 || routable[0].AgentSessionID != "keep" {
		t.Fatalf("routable chats = %v (err %v), want only keep", chatIDs(routable), err)
	}
	if err := chats.UpdateTmuxSessionName(ctx, "bin", &pane); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("point a trashed chat at a pane = %v, want domain.ErrNotFound", err)
	}
	if err := chats.MarkReclaimed(ctx, "bin", "x"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("reclaim a trashed chat = %v, want domain.ErrNotFound", err)
	}
	if err := chats.DeleteByAgentSessionID(ctx, "bin"); err != nil {
		t.Fatalf("delete trashed chat: %v", err)
	}

	trashed, err := chats.ListTrashedBySession(ctx, sessionID)
	if err != nil || len(trashed) != 1 {
		t.Fatalf("trashed chats = %v (err %v), want bin", chatIDs(trashed), err)
	}
	if trashed[0].TrashedAt == nil || trashed[0].TrashedAt.IsZero() {
		t.Errorf("trashed_at = %v, want a time", trashed[0].TrashedAt)
	}
	if trashed[0].TmuxSessionName != nil {
		t.Errorf("trashed chat still names pane %q", *trashed[0].TmuxSessionName)
	}

	if err := chats.MarkTrashed(ctx, "bin"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("trash an already-trashed chat = %v, want domain.ErrNotFound", err)
	}
}

// Restore brings a chat back only into the session it was trashed from.
func TestAgentChatStoreRestoreReturnsTheChatToItsOwnSession(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	sessionID := seedChatSession(t, db)
	chats := NewAgentChatStore(db)
	seedTrashChats(t, chats, sessionID, "bin")
	if err := chats.MarkTrashed(ctx, "bin"); err != nil {
		t.Fatalf("trash: %v", err)
	}

	if err := chats.MarkRestored(ctx, "other-session", "bin"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("restore into another session = %v, want domain.ErrNotFound", err)
	}
	if err := chats.MarkRestored(ctx, sessionID, "bin"); err != nil {
		t.Fatalf("restore: %v", err)
	}
	chat, err := chats.GetByAgentSessionID(ctx, "bin")
	if err != nil {
		t.Fatalf("get restored chat: %v", err)
	}
	if chat.TrashedAt != nil || chat.SessionID != sessionID {
		t.Fatalf("restored chat = %+v, want untrashed in %s", chat, sessionID)
	}
	if trashed, _ := chats.ListTrashedBySession(ctx, sessionID); len(trashed) != 0 {
		t.Fatalf("trash after restore = %v, want empty", chatIDs(trashed))
	}
	if err := chats.MarkRestored(ctx, sessionID, "bin"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("restore a live chat = %v, want domain.ErrNotFound", err)
	}
}

// Trashing drops the chat's proxy tokens and cancels its unfinished watches,
// including a merge watch on the session's own PR, which a reclaim spares.
func TestAgentChatStoreTrashDropsTokensAndCancelsWatches(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	sessionID := seedChatSession(t, db)
	if _, err := db.Exec(`UPDATE sessions SET pr_number = 7 WHERE id = ?`, sessionID); err != nil {
		t.Fatalf("set pr number: %v", err)
	}
	chats := NewAgentChatStore(db)
	seedTrashChats(t, chats, sessionID, "keep", "bin")
	tokens := NewProxyTokenStore(db)
	for _, id := range []string{"keep", "bin"} {
		if err := tokens.Upsert(ctx, ProxyTokenRecord{TokenSHA256: hexDigest(id[0]), SessionID: sessionID, AgentSessionID: id, AccountID: "acct-1", IsChatShaped: true}); err != nil {
			t.Fatalf("persist token for %s: %v", id, err)
		}
	}
	callbacks := NewGitHubCallbackStore(db)
	watch := func(chat string, trigger models.GitHubCallbackTrigger) string {
		t.Helper()
		cb, _, err := callbacks.Create(ctx, CreateGitHubCallbackParams{TargetChatID: chat, RepoOwner: "test", RepoName: "repo", PRNumber: 7, Trigger: trigger, Message: "watch", IndependentWatch: true})
		if err != nil {
			t.Fatalf("create watch: %v", err)
		}
		return cb.ID
	}
	failed := watch("bin", models.GitHubCallbackTriggerChecksFailed)
	ownMerge := watch("bin", models.GitHubCallbackTriggerMerged)
	other := watch("keep", models.GitHubCallbackTriggerChecksFailed)

	if err := chats.MarkTrashed(ctx, "bin"); err != nil {
		t.Fatalf("trash: %v", err)
	}

	rows, err := tokens.List(ctx)
	if err != nil || len(rows) != 1 || rows[0].AgentSessionID != "keep" {
		t.Fatalf("proxy tokens after trash = %+v (err %v), want only keep's", rows, err)
	}
	for id, want := range map[string]models.GitHubCallbackState{
		failed: models.GitHubCallbackStateCanceled, ownMerge: models.GitHubCallbackStateCanceled, other: models.GitHubCallbackStateActive,
	} {
		got, err := callbacks.Get(ctx, id)
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		if got.State != want {
			t.Errorf("%s watch on %s = %s, want %s", got.Trigger, got.TargetChatID, got.State, want)
		}
		if want == models.GitHubCallbackStateCanceled && (got.LastEvent == nil || *got.LastEvent != TrashedCallbackEvent) {
			t.Errorf("%s watch last_event = %v, want %q", got.Trigger, got.LastEvent, TrashedCallbackEvent)
		}
	}
}

// A trashed chat is removed permanently with its session.
func TestAgentChatStore_Sessions_AC289101_SessionDeletePurgesItsTrash(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	sessionID := seedChatSession(t, db)
	chats := NewAgentChatStore(db)
	seedTrashChats(t, chats, sessionID, "bin")
	if err := chats.MarkTrashed(ctx, "bin"); err != nil {
		t.Fatalf("trash: %v", err)
	}
	if err := NewSessionStore(db).Delete(ctx, sessionID); err != nil {
		t.Fatalf("delete session: %v", err)
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_chats WHERE agent_session_id = 'bin'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("trashed chat rows after session delete = %d, want 0", n)
	}
}
