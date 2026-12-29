package db

import (
	"reflect"
	"testing"

	"github.com/recurser/bossd/internal/domain"
)

func TestChatHandoverStore(t *testing.T) {
	database := setupTestDB(t)
	repo := createTestRepo(t, NewRepoStore(database))
	sess := createTestSession(t, NewSessionStore(database), repo.ID)
	chat, err := NewAgentChatStore(database).Create(t.Context(), CreateAgentChatParams{SessionID: sess.ID, AgentSessionID: "a1"})
	if err != nil {
		t.Fatal(err)
	}
	store := NewChatHandoverStore(database)
	provider := "claude-own-id"
	want, err := store.Create(t.Context(), domain.ChatHandover{
		ChatID: chat.ID, FromAgentName: "claude", FromProviderSessionID: &provider, FromModel: "opus", FromEffort: "high",
		ToAgentName: "codex", IsAutomatic: true, Facts: []domain.HandoverFact{{Name: "Changes", Text: "8 files"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.List(t.Context(), chat.ID)
	if err != nil || len(got) != 1 || !reflect.DeepEqual(got[0], want) || want.CreatedAt.IsZero() {
		t.Fatalf("list = %+v, %v; want %+v", got, err, want)
	}
	if err := store.Delete(t.Context(), want.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := store.List(t.Context(), chat.ID); err != nil || len(got) != 0 {
		t.Errorf("after deleting: %+v, %v", got, err)
	}
}
