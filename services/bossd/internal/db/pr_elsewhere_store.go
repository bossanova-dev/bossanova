package db

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/recurser/bossd/internal/db/sqlcgen"
)

// PRElsewhereStore keeps the pull requests once seen with a session on another
// of the person's computers.
type PRElsewhereStore struct {
	db *sql.DB
}

// NewPRElsewhereStore creates a SQLite-backed PRElsewhereStore.
func NewPRElsewhereStore(db *sql.DB) *PRElsewhereStore { return &PRElsewhereStore{db: db} }

// ListNumbers returns the repository's, lowest number first.
func (s *PRElsewhereStore) ListNumbers(ctx context.Context, repoID string) ([]int, error) {
	rows, err := sqlcgen.New(s.db).ListPRsElsewhere(ctx, repoID)
	if err != nil {
		return nil, fmt.Errorf("list pull requests on other computers: %w", err)
	}
	return mapRows(rows, func(n int64) int { return int(n) }), nil
}

// RecordNumber remembers one; doing so twice changes nothing.
func (s *PRElsewhereStore) RecordNumber(ctx context.Context, repoID string, prNumber int) error {
	err := sqlcgen.New(s.db).RecordPRElsewhere(ctx, sqlcgen.RecordPRElsewhereParams{RepoID: repoID, PrNumber: int64(prNumber)})
	if err != nil {
		return fmt.Errorf("remember a pull request on another computer: %w", err)
	}
	return nil
}
