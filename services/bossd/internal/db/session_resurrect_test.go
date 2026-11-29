package db

import (
	"context"
	"testing"

	"github.com/recurser/bossalib/machine"
)

func TestResurrectToState_StampsResurrectedAt(t *testing.T) {
	database := setupTestDB(t)
	repoStore := NewRepoStore(database)
	store := NewSessionStore(database)
	ctx := context.Background()
	repo := createTestRepo(t, repoStore)

	id, _ := newResurrectTestSession(t, store, repo.ID, "resurrect-stamps-marker")

	resurrected, err := store.SetResurrectedState(ctx, id, int(machine.ImplementingPlan))
	if err != nil {
		t.Fatalf("SetResurrectedState: %v", err)
	}
	if !resurrected {
		t.Fatal("SetResurrectedState returned false, want true")
	}

	freshStore := NewSessionStore(database)
	got, err := freshStore.Get(ctx, id)
	if err != nil {
		t.Fatalf("get after resurrect: %v", err)
	}
	if got.ArchivedAt != nil {
		t.Fatalf("ArchivedAt after resurrect = %v, want nil", got.ArchivedAt)
	}
	if got.State != machine.ImplementingPlan {
		t.Fatalf("state after resurrect = %v, want ImplementingPlan", got.State)
	}
	if got.ResurrectedAt == nil || got.ResurrectedAt.IsZero() {
		t.Fatalf("ResurrectedAt after resurrect = %v, want non-zero timestamp", got.ResurrectedAt)
	}
}

func TestRollbackFailedResurrect_ClearsResurrectedAt(t *testing.T) {
	database := setupTestDB(t)
	repoStore := NewRepoStore(database)
	store := NewSessionStore(database)
	ctx := context.Background()
	repo := createTestRepo(t, repoStore)

	id, originalArchivedAt := newResurrectTestSession(t, store, repo.ID, "rollback-clears-marker")

	if resurrected, err := store.SetResurrectedState(ctx, id, int(machine.ImplementingPlan)); err != nil || !resurrected {
		t.Fatalf("SetResurrectedState = %v, %v; want true, nil", resurrected, err)
	}

	restored, err := store.SetFailedResurrectRolledBack(ctx, id, originalArchivedAt, int(machine.Merged), int(machine.ImplementingPlan))
	if err != nil {
		t.Fatalf("SetFailedResurrectRolledBack: %v", err)
	}
	if !restored {
		t.Fatal("SetFailedResurrectRolledBack returned false, want true")
	}

	freshStore := NewSessionStore(database)
	got, err := freshStore.Get(ctx, id)
	if err != nil {
		t.Fatalf("get after rollback: %v", err)
	}
	if got.ResurrectedAt != nil {
		t.Fatalf("ResurrectedAt after rollback = %v, want nil", got.ResurrectedAt)
	}
	if got.ArchivedAt == nil || !got.ArchivedAt.Equal(originalArchivedAt) {
		t.Fatalf("ArchivedAt after rollback = %v, want original %v", got.ArchivedAt, originalArchivedAt)
	}
	if got.State != machine.Merged {
		t.Fatalf("state after rollback = %v, want Merged", got.State)
	}
}

func TestMarkArchived_ClearsResurrectedAt(t *testing.T) {
	database := setupTestDB(t)
	repoStore := NewRepoStore(database)
	store := NewSessionStore(database)
	ctx := context.Background()
	repo := createTestRepo(t, repoStore)

	id, _ := newResurrectTestSession(t, store, repo.ID, "archive-clears-marker")

	if resurrected, err := store.SetResurrectedState(ctx, id, int(machine.ImplementingPlan)); err != nil || !resurrected {
		t.Fatalf("SetResurrectedState = %v, %v; want true, nil", resurrected, err)
	}
	if err := store.MarkArchived(ctx, id); err != nil {
		t.Fatalf("MarkArchived: %v", err)
	}

	freshStore := NewSessionStore(database)
	got, err := freshStore.Get(ctx, id)
	if err != nil {
		t.Fatalf("get after archive: %v", err)
	}
	if got.ArchivedAt == nil {
		t.Fatal("ArchivedAt after archive = nil, want non-nil")
	}
	if got.ResurrectedAt != nil {
		t.Fatalf("ResurrectedAt after archive = %v, want nil", got.ResurrectedAt)
	}
}

func TestMarkResurrected_StampsUnarchivedOnly(t *testing.T) {
	database := setupTestDB(t)
	repoStore := NewRepoStore(database)
	store := NewSessionStore(database)
	ctx := context.Background()
	repo := createTestRepo(t, repoStore)

	live, err := store.Create(ctx, CreateSessionParams{
		RepoID:       repo.ID,
		Title:        "mark-resurrected-live",
		WorktreePath: "/tmp/wt/mark-resurrected-live",
		BranchName:   "feat/mark-resurrected-live",
		BaseBranch:   "main",
	})
	if err != nil {
		t.Fatalf("create live session: %v", err)
	}

	marked, err := store.MarkResurrected(ctx, live.ID)
	if err != nil {
		t.Fatalf("MarkResurrected on live row: %v", err)
	}
	if !marked {
		t.Fatal("MarkResurrected on live row returned false, want true")
	}

	freshStore := NewSessionStore(database)
	gotLive, err := freshStore.Get(ctx, live.ID)
	if err != nil {
		t.Fatalf("get live session: %v", err)
	}
	if gotLive.ResurrectedAt == nil || gotLive.ResurrectedAt.IsZero() {
		t.Fatalf("ResurrectedAt on live row = %v, want non-zero timestamp", gotLive.ResurrectedAt)
	}

	archivedID, _ := newResurrectTestSession(t, store, repo.ID, "mark-resurrected-archived")
	marked, err = store.MarkResurrected(ctx, archivedID)
	if err != nil {
		t.Fatalf("MarkResurrected on archived row: %v", err)
	}
	if marked {
		t.Fatal("MarkResurrected on archived row returned true, want false")
	}

	gotArchived, err := freshStore.Get(ctx, archivedID)
	if err != nil {
		t.Fatalf("get archived session: %v", err)
	}
	if gotArchived.ResurrectedAt != nil {
		t.Fatalf("ResurrectedAt on archived row = %v, want nil", gotArchived.ResurrectedAt)
	}

	marked, err = store.MarkResurrected(ctx, "missing-session-id")
	if err != nil {
		t.Fatalf("MarkResurrected on missing row: %v", err)
	}
	if marked {
		t.Fatal("MarkResurrected on missing row returned true, want false")
	}
}
