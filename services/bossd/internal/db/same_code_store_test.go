package db

import (
	"testing"

	"github.com/recurser/bossd/internal/domain"
)

func TestSameCodeStore(t *testing.T) {
	database := setupTestDB(t)
	repo := createTestRepo(t, NewRepoStore(database))
	sessions := NewSessionStore(database)
	older, newer := createTestSession(t, sessions, repo.ID), createTestSession(t, sessions, repo.ID)
	store := NewSameCodeStore(database)
	pair := domain.SameCodePair{SessionID: newer.ID, OtherSessionID: older.ID, OtherBranch: "coupons", State: domain.SameCodeStacking, FunctionName: "cartTotal", File: "cart.ts"}
	for _, state := range []domain.SameCodeState{domain.SameCodeStacking, domain.SameCodeStacked} {
		pair.State, pair.IsTold = state, true
		if err := store.Upsert(t.Context(), pair); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.List(t.Context())
	if err != nil || len(got) != 1 {
		t.Fatalf("pairs = %+v, %v; want one", got, err)
	}
	pair.CreatedAt = got[0].CreatedAt
	if got[0] != pair || pair.CreatedAt.IsZero() {
		t.Errorf("pair = %+v; want %+v", got[0], pair)
	}
	if err := store.Delete(t.Context(), newer.ID, older.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := store.List(t.Context()); err != nil || len(got) != 0 {
		t.Errorf("after deleting: %+v, %v", got, err)
	}
}
