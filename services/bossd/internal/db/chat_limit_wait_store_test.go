package db

import (
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"
)

func TestChatLimitWaitStore(t *testing.T) {
	database := setupTestDB(t)
	repo := createTestRepo(t, NewRepoStore(database))
	sess := createTestSession(t, NewSessionStore(database), repo.ID)
	store := NewChatLimitWaitStore(database)
	want := domain.ChatLimitWait{AgentSessionID: "a1", SessionID: sess.ID, ResumeAt: time.Date(2026, 12, 29, 14, 20, 0, 0, time.UTC)}
	for _, at := range []time.Time{want.ResumeAt.Add(-time.Hour), want.ResumeAt} {
		if err := store.Upsert(t.Context(), domain.ChatLimitWait{AgentSessionID: "a1", SessionID: sess.ID, ResumeAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := store.List(t.Context()); err != nil || len(got) != 1 || got[0] != want {
		t.Fatalf("list = %+v, %v; want %+v", got, err, want)
	}
	if err := store.Delete(t.Context(), "a1"); err != nil {
		t.Fatal(err)
	}
	if got, err := store.List(t.Context()); err != nil || len(got) != 0 {
		t.Errorf("after deleting: %+v, %v", got, err)
	}
}
