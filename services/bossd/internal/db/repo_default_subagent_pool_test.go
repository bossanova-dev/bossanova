package db

import (
	"context"
	"testing"
)

// TestRepoStore_DefaultSubagentPool_RoundTrip: a repo starts with no default
// subagent pool, an update sets and clears it, an update that leaves it out
// keeps it, and every read path returns the stored value.
func TestRepoStore_DefaultSubagentPool_RoundTrip(t *testing.T) {
	store := NewRepoStore(setupTestDB(t))
	ctx := context.Background()
	repo := createTestRepo(t, store)

	if repo.DefaultSubagentPool != "" {
		t.Fatalf("new repo default pool = %q, want none", repo.DefaultSubagentPool)
	}

	pool := "zai"
	updated, err := store.Update(ctx, repo.ID, UpdateRepoParams{DefaultSubagentPool: &pool})
	if err != nil {
		t.Fatalf("set pool: %v", err)
	}
	if updated.DefaultSubagentPool != "zai" {
		t.Fatalf("update returned pool = %q, want zai", updated.DefaultSubagentPool)
	}

	name := "renamed"
	if _, err := store.Update(ctx, repo.ID, UpdateRepoParams{DisplayName: &name}); err != nil {
		t.Fatalf("update without the pool: %v", err)
	}
	got, err := store.Get(ctx, repo.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.DefaultSubagentPool != "zai" {
		t.Fatalf("an update that left the pool out changed it to %q", got.DefaultSubagentPool)
	}
	listed, err := store.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(listed) != 1 || listed[0].DefaultSubagentPool != "zai" {
		t.Fatalf("list = %+v, want the repo carrying pool zai", listed)
	}

	empty := ""
	cleared, err := store.Update(ctx, repo.ID, UpdateRepoParams{DefaultSubagentPool: &empty})
	if err != nil {
		t.Fatalf("clear pool: %v", err)
	}
	if cleared.DefaultSubagentPool != "" {
		t.Fatalf("cleared pool = %q, want none", cleared.DefaultSubagentPool)
	}
}
