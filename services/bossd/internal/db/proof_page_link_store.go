package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/recurser/bossalib/contract/cloud/sqlutil"
	"github.com/recurser/bossd/internal/db/sqlcgen"
	"github.com/recurser/bossd/internal/domain"
)

// ProofPageLinkStore keeps the page URL of each hosted proof page this daemon
// published. The URL carries the page key in its fragment, which never leaves
// this machine, so the store is the only place a later open can read it from.
type ProofPageLinkStore struct{ db *sql.DB }

// NewProofPageLinkStore creates a SQLite-backed proof page link store.
func NewProofPageLinkStore(db *sql.DB) *ProofPageLinkStore {
	return &ProofPageLinkStore{db: db}
}

// Upsert records link, replacing an earlier publish of the same head.
func (s *ProofPageLinkStore) Upsert(ctx context.Context, link domain.ProofPageLink) error {
	if link.RepoID == "" || link.PRNumber < 1 || link.HeadSHA == "" || link.PageURL == "" {
		return errors.New("record proof page link: repo, pull request, head and page are required")
	}
	if link.PublishedAt.IsZero() {
		link.PublishedAt = time.Now()
	}
	if err := sqlcgen.New(s.db).UpsertProofPageLink(ctx, sqlcgen.UpsertProofPageLinkParams{
		RepoID: link.RepoID, PrNumber: int64(link.PRNumber), HeadSha: link.HeadSHA,
		PageUrl: link.PageURL, PublishedAt: sqlutil.FormatTime(link.PublishedAt),
	}); err != nil {
		return fmt.Errorf("record proof page link: %w", err)
	}
	return nil
}

// GetNewest returns the most recently published link for a repository's pull
// request, or domain.ErrNotFound when this daemon published none.
func (s *ProofPageLinkStore) GetNewest(ctx context.Context, repoID string, prNumber int) (domain.ProofPageLink, error) {
	row, err := sqlcgen.New(s.db).GetLatestProofPageLink(ctx, sqlcgen.GetLatestProofPageLinkParams{RepoID: repoID, PrNumber: int64(prNumber)})
	if err != nil {
		return domain.ProofPageLink{}, notFound(err)
	}
	return proofPageLinkFromRow(row), nil
}

// GetByHead returns the link this daemon published for one head of a
// repository's pull request, or domain.ErrNotFound when it published none.
func (s *ProofPageLinkStore) GetByHead(ctx context.Context, repoID string, prNumber int, headSHA string) (domain.ProofPageLink, error) {
	row, err := sqlcgen.New(s.db).GetProofPageLink(ctx, sqlcgen.GetProofPageLinkParams{RepoID: repoID, PrNumber: int64(prNumber), HeadSha: headSHA})
	if err != nil {
		return domain.ProofPageLink{}, notFound(err)
	}
	return proofPageLinkFromRow(row), nil
}

// ListByHeads returns the link this daemon published for each requested head,
// keyed by head, in one query per chunk of keys. A head with no link is absent
// from the map, where GetByHead returns domain.ErrNotFound.
func (s *ProofPageLinkStore) ListByHeads(ctx context.Context, keys []domain.ProofPageLinkKey) (map[domain.ProofPageLinkKey]domain.ProofPageLink, error) {
	wanted := make(map[domain.ProofPageLinkKey]struct{}, len(keys))
	for _, k := range keys {
		wanted[k] = struct{}{}
	}
	out := make(map[domain.ProofPageLinkKey]domain.ProofPageLink, len(keys))
	err := forEachChunk(keys, func(chunk []domain.ProofPageLinkKey) error {
		var params sqlcgen.ListProofPageLinksByHeadsParams
		for _, k := range chunk {
			params.RepoIds = append(params.RepoIds, k.RepoID)
			params.PrNumbers = append(params.PrNumbers, int64(k.PRNumber))
			params.HeadShas = append(params.HeadShas, k.HeadSHA)
		}
		rows, err := sqlcgen.New(s.db).ListProofPageLinksByHeads(ctx, params)
		if err != nil {
			return fmt.Errorf("list proof page links by heads: %w", err)
		}
		for _, row := range rows {
			link := proofPageLinkFromRow(row)
			if _, ok := wanted[link.Key()]; ok {
				out[link.Key()] = link
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func proofPageLinkFromRow(row sqlcgen.ProofPageLink) domain.ProofPageLink {
	return domain.ProofPageLink{
		RepoID: row.RepoID, PRNumber: int(row.PrNumber), HeadSHA: row.HeadSha,
		PageURL: row.PageUrl, PublishedAt: sqlutil.ParseTime(row.PublishedAt),
	}
}
