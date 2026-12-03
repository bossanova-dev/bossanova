package db

import (
	"context"
	"os"
	"testing"

	"github.com/recurser/bossd/internal/dbtest"
	"github.com/recurser/bossd/internal/domain"
)

func TestSessionOrchestratorDesignation(t *testing.T) {
	database := setupTestDB(t)
	store := NewSessionStore(database)
	repo := createTestRepo(t, NewRepoStore(database))
	ctx := context.Background()
	create := func(title string) string {
		t.Helper()
		sess, err := store.Create(ctx, CreateSessionParams{RepoID: repo.ID, Title: title, BranchName: title, BaseBranch: "main"})
		if err != nil {
			t.Fatal(err)
		}
		if sess.IsOrchestrator {
			t.Fatalf("new session %s is an orchestrator", title)
		}
		return sess.ID
	}
	first, second := create("first"), create("second")
	designations := func() map[string]bool {
		t.Helper()
		sessions, err := store.List(ctx, repo.ID)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, sess := range sessions {
			got[sess.ID] = sess.IsOrchestrator
		}
		return got
	}
	update := func(id string, params domain.UpdateSessionParams) {
		t.Helper()
		if _, err := store.Update(ctx, id, params); err != nil {
			t.Fatal(err)
		}
	}
	isOrchestrator, notOrchestrator := true, false
	title := "renamed"

	update(first, domain.UpdateSessionParams{IsOrchestrator: &isOrchestrator})
	update(second, domain.UpdateSessionParams{IsOrchestrator: &isOrchestrator})
	if got := designations(); !got[first] || !got[second] {
		t.Fatalf("after designating both = %v, want both orchestrators", got)
	}

	update(first, domain.UpdateSessionParams{Title: &title})
	if got, err := store.Get(ctx, first); err != nil || !got.IsOrchestrator {
		t.Fatalf("update without the field cleared it: %+v %v", got, err)
	}

	update(first, domain.UpdateSessionParams{IsOrchestrator: &notOrchestrator})
	if got := designations(); got[first] || !got[second] {
		t.Fatalf("after clearing first = %v, want only second", got)
	}
}

func TestSessionOrchestratorMigrationRoundTrip(t *testing.T) {
	database, err := OpenInMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	migrations := os.DirFS(migrationsDir())
	for _, up := range []bool{true, false, true} {
		if up {
			err = dbtest.RunUpTo(database, migrations, 20261203120000)
		} else {
			err = dbtest.RunDownTo(database, migrations, 20261202130000)
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, exists := tableColumns(t, database, "sessions")["is_orchestrator"]; exists != up {
			t.Fatalf("is_orchestrator exists=%v up=%v", exists, up)
		}
	}
}
