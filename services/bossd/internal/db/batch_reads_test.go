package db

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"
)

func batchReadSessions(t *testing.T, n int) (*sql.DB, []string) {
	t.Helper()
	sqlDB := setupTestDB(t)
	repo := createTestRepo(t, NewRepoStore(sqlDB))
	sessions := NewSessionStore(sqlDB)
	ids := make([]string, n)
	for i := range ids {
		title := fmt.Sprintf("s%d", i)
		sess, err := sessions.Create(context.Background(), CreateSessionParams{
			RepoID: repo.ID, Title: title, WorktreePath: "/tmp/wt/" + title, BranchName: "feat/" + title, BaseBranch: "main",
		})
		if err != nil {
			t.Fatalf("create session: %v", err)
		}
		ids[i] = sess.ID
	}
	return sqlDB, ids
}

func TestRotationEventStore_ListBySessionsMatchesPerSession(t *testing.T) {
	sqlDB, ids := batchReadSessions(t, 4)
	ctx := context.Background()
	store := NewRotationEventStore(sqlDB)
	base := time.Now().UTC().Truncate(time.Second)
	// ids[3] gets no events; the others get more than the cap, with a tie on
	// created_at so the id tiebreak is exercised.
	for si, sid := range ids[:3] {
		for i := range 7 + si {
			ev := RotationEvent{ID: fmt.Sprintf("ev-%d-%d", si, i), SessionID: sid, Provider: "claude", Outcome: "ROTATION_OUTCOME_ROTATED", CreatedAt: base.Add(time.Duration(i/2) * time.Second)}
			if err := store.Create(ctx, ev); err != nil {
				t.Fatalf("Create: %v", err)
			}
		}
	}
	got, err := store.ListBySessions(ctx, ids, 5)
	if err != nil {
		t.Fatal(err)
	}
	for _, sid := range ids {
		want, err := store.ListBySession(ctx, sid, 5)
		if err != nil {
			t.Fatal(err)
		}
		if len(want) == 0 {
			if _, ok := got[sid]; ok {
				t.Fatalf("session %s without events present in batch result", sid)
			}
			continue
		}
		if !reflect.DeepEqual(got[sid], want) {
			t.Fatalf("session %s: batch %+v, per-session %+v", sid, got[sid], want)
		}
	}
}

func TestCheckSnapshotStore_ListLatestBySessionsMatchesPerSession(t *testing.T) {
	sqlDB, ids := batchReadSessions(t, 3)
	ctx := context.Background()
	store := NewCheckSnapshotStore(sqlDB)
	base := time.Date(2026, 10, 13, 23, 0, 0, 0, time.UTC)
	for si, sid := range ids[:2] {
		for i := range 4 + si {
			snap := CheckSnapshot{SessionID: sid, HeadSHA: fmt.Sprintf("head-%d", i%2), PolledAt: base.Add(time.Duration(i) * time.Minute), RawJSON: "[]"}
			if err := store.Create(ctx, snap); err != nil {
				t.Fatalf("Create: %v", err)
			}
		}
	}
	got, err := store.ListLatestBySessions(ctx, ids)
	if err != nil {
		t.Fatal(err)
	}
	for _, sid := range ids {
		want, err := store.ListBySession(ctx, sid, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(want) == 0 {
			if _, ok := got[sid]; ok {
				t.Fatalf("session %s without snapshots present in batch result", sid)
			}
			continue
		}
		if !reflect.DeepEqual(got[sid], want[0]) {
			t.Fatalf("session %s: batch %+v, per-session %+v", sid, got[sid], want[0])
		}
	}
}

func TestProofPageLinkStore_ListByHeadsMatchesGetByHead(t *testing.T) {
	sqlDB := setupTestDB(t)
	repo := createTestRepo(t, NewRepoStore(sqlDB))
	ctx := context.Background()
	store := NewProofPageLinkStore(sqlDB)
	base := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	for _, l := range []domain.ProofPageLink{
		{RepoID: repo.ID, PRNumber: 7, HeadSHA: "aaaa", PageURL: "https://p/7a#k=1", PublishedAt: base},
		{RepoID: repo.ID, PRNumber: 7, HeadSHA: "bbbb", PageURL: "https://p/7b#k=2", PublishedAt: base},
		{RepoID: repo.ID, PRNumber: 8, HeadSHA: "bbbb", PageURL: "https://p/8b#k=3", PublishedAt: base},
	} {
		if err := store.Upsert(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	// (8, aaaa) is a cross-product false positive of the three IN lists and
	// (9, cccc) has no row; neither may appear.
	keys := []domain.ProofPageLinkKey{
		{RepoID: repo.ID, PRNumber: 7, HeadSHA: "aaaa"},
		{RepoID: repo.ID, PRNumber: 8, HeadSHA: "bbbb"},
		{RepoID: repo.ID, PRNumber: 9, HeadSHA: "cccc"},
	}
	got, err := store.ListByHeads(ctx, keys)
	if err != nil {
		t.Fatal(err)
	}
	probe := append(slices.Clone(keys), domain.ProofPageLinkKey{RepoID: repo.ID, PRNumber: 8, HeadSHA: "aaaa"}, domain.ProofPageLinkKey{RepoID: repo.ID, PRNumber: 7, HeadSHA: "bbbb"})
	for _, k := range probe {
		want, err := store.GetByHead(ctx, k.RepoID, k.PRNumber, k.HeadSHA)
		if err != nil {
			if _, ok := got[k]; ok {
				t.Fatalf("%+v has no link but is in the batch result", k)
			}
			continue
		}
		requested := false
		for _, rk := range keys {
			requested = requested || rk == k
		}
		if !requested {
			if _, ok := got[k]; ok {
				t.Fatalf("%+v was not requested but is in the batch result", k)
			}
			continue
		}
		if !reflect.DeepEqual(got[k], want) {
			t.Fatalf("%+v: batch %+v, GetByHead %+v", k, got[k], want)
		}
	}
	if len(got) != 2 {
		t.Fatalf("batch returned %d links, want 2", len(got))
	}
}
