package db

import (
	"reflect"
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"
)

func TestMergeRuleStoreKeepsAnswers(t *testing.T) {
	database, ctx := setupTestDB(t), t.Context()
	repo, store := createTestRepo(t, NewRepoStore(database)), NewMergeRuleStore(database)
	if last, err := store.GetLastSuggestion(ctx); err != nil || !last.IsZero() {
		t.Errorf("last suggestion before any = %v, %v", last, err)
	}
	if got, err := store.Get(ctx, repo.ID); err != nil || !reflect.DeepEqual(got, domain.MergeRuleAnswers{RepoID: repo.ID}) {
		t.Errorf("answers before any = %+v, %v", got, err)
	}
	want := domain.MergeRuleAnswers{
		RepoID: repo.ID, SuggestedPath: "docs/**", SuggestedAt: time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC),
		Dismissed: []string{"web/**"}, ChangeSessionID: "session-1",
	}
	for range 2 {
		if err := store.Upsert(ctx, want); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := store.Get(ctx, repo.ID); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("answers = %+v, %v, want %+v", got, err, want)
	}
	if last, err := store.GetLastSuggestion(ctx); err != nil || !last.Equal(want.SuggestedAt) {
		t.Errorf("last suggestion = %v, %v", last, err)
	}
	session := createTestSession(t, NewSessionStore(database), repo.ID)
	if _, err := database.ExecContext(ctx, `UPDATE sessions SET pr_number = 7, pr_readied_at = '2026-12-28T09:00:00.000Z', person_replied_at = '2026-12-28T10:00:00.000Z' WHERE id = ?`, session.ID); err != nil {
		t.Fatal(err)
	}
	replies, err := store.ListReplies(ctx, repo.ID)
	if err != nil || len(replies) != 1 || replies[0].Number != 7 || replies[0].At.Hour() != 10 {
		t.Errorf("replies = %+v, %v", replies, err)
	}
}
