package db

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"
)

func TestProofPageLinkStore_Sessions_AC279001_NewestPublishWins(t *testing.T) {
	ctx := context.Background()
	sqlDB := setupTestDB(t)
	repo := createTestRepo(t, NewRepoStore(sqlDB))
	store := NewProofPageLinkStore(sqlDB)

	if _, err := store.GetNewest(ctx, repo.ID, 7); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("GetNewest before any publish = %v, want ErrNotFound", err)
	}
	base := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	older := domain.ProofPageLink{RepoID: repo.ID, PRNumber: 7, HeadSHA: "aaaa", PageURL: "https://review.example/review/acme/widgets/7?head=aaaa#k=old", PublishedAt: base}
	newer := domain.ProofPageLink{RepoID: repo.ID, PRNumber: 7, HeadSHA: "bbbb", PageURL: "https://review.example/review/acme/widgets/7?head=bbbb#k=new", PublishedAt: base.Add(time.Minute)}
	other := domain.ProofPageLink{RepoID: repo.ID, PRNumber: 8, HeadSHA: "cccc", PageURL: "https://review.example/review/acme/widgets/8?head=cccc#k=other", PublishedAt: base.Add(time.Hour)}
	for _, link := range []domain.ProofPageLink{newer, older, other} {
		if err := store.Upsert(ctx, link); err != nil {
			t.Fatalf("Upsert(%s): %v", link.HeadSHA, err)
		}
	}
	got, err := store.GetNewest(ctx, repo.ID, 7)
	if err != nil {
		t.Fatal(err)
	}
	if got.PageURL != newer.PageURL || got.HeadSHA != "bbbb" || !got.PublishedAt.Equal(newer.PublishedAt) {
		t.Fatalf("GetNewest = %+v, want the newer head's link with its key fragment", got)
	}

	republished := older
	republished.PageURL = "https://review.example/review/acme/widgets/7?head=aaaa#k=again"
	republished.PublishedAt = base.Add(2 * time.Minute)
	if err := store.Upsert(ctx, republished); err != nil {
		t.Fatal(err)
	}
	got, err = store.GetNewest(ctx, repo.ID, 7)
	if err != nil {
		t.Fatal(err)
	}
	if got.PageURL != republished.PageURL {
		t.Fatalf("after republishing a head, GetNewest = %q, want %q", got.PageURL, republished.PageURL)
	}
}

func TestProofPageLinkStore_RefusesIncompleteLink(t *testing.T) {
	store := NewProofPageLinkStore(setupTestDB(t))
	if err := store.Upsert(context.Background(), domain.ProofPageLink{RepoID: "repo", PRNumber: 1, HeadSHA: "aaaa"}); err == nil {
		t.Fatal("Upsert without a page URL succeeded")
	}
}

func TestProofPageLinkStore_GetByHeadReturnsOnlyThatHead(t *testing.T) {
	ctx := context.Background()
	sqlDB := setupTestDB(t)
	repo := createTestRepo(t, NewRepoStore(sqlDB))
	store := NewProofPageLinkStore(sqlDB)
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	older := domain.ProofPageLink{RepoID: repo.ID, PRNumber: 7, HeadSHA: "aaaa", PageURL: "https://review.example/7?head=aaaa#k=old", PublishedAt: base}
	newer := domain.ProofPageLink{RepoID: repo.ID, PRNumber: 7, HeadSHA: "bbbb", PageURL: "https://review.example/7?head=bbbb#k=new", PublishedAt: base.Add(time.Minute)}
	for _, link := range []domain.ProofPageLink{older, newer} {
		if err := store.Upsert(ctx, link); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.GetByHead(ctx, repo.ID, 7, "aaaa")
	if err != nil || got.PageURL != older.PageURL {
		t.Fatalf("GetByHead(aaaa) = %+v, %v; want the older head's link, not the newest", got, err)
	}
	for _, miss := range []struct {
		pr   int
		head string
	}{{7, "cccc"}, {8, "aaaa"}} {
		if _, err := store.GetByHead(ctx, repo.ID, miss.pr, miss.head); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("GetByHead(%d, %s) = %v, want ErrNotFound", miss.pr, miss.head, err)
		}
	}
}
