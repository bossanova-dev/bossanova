package db

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/recurser/bossd/internal/db/sqlcgen"
	"github.com/recurser/bossd/internal/domain"
)

// SameCodeStore keeps what was decided about sessions that change the same
// function.
type SameCodeStore struct {
	db *sql.DB
}

// NewSameCodeStore creates a SQLite-backed SameCodeStore.
func NewSameCodeStore(db *sql.DB) *SameCodeStore { return &SameCodeStore{db: db} }

// Upsert records p, replacing what was known about the same two.
func (s *SameCodeStore) Upsert(ctx context.Context, p domain.SameCodePair) error {
	err := sqlcgen.New(s.db).UpsertSameCodePair(ctx, sqlcgen.UpsertSameCodePairParams{
		SessionID: p.SessionID, OtherSessionID: p.OtherSessionID, OtherBranch: p.OtherBranch,
		State: string(p.State), FunctionName: p.FunctionName, File: p.File,
		IsTold: p.IsTold, IsOtherTold: p.IsOtherTold, IsAsked: p.IsAsked,
	})
	if err != nil {
		return fmt.Errorf("save same-code pair: %w", err)
	}
	return nil
}

// List returns every pair, oldest first.
func (s *SameCodeStore) List(ctx context.Context) ([]domain.SameCodePair, error) {
	rows, err := sqlcgen.New(s.db).ListSameCodePairs(ctx)
	if err != nil {
		return nil, fmt.Errorf("list same-code pairs: %w", err)
	}
	return mapRows(rows, func(row sqlcgen.SameCodePair) domain.SameCodePair {
		return domain.SameCodePair{
			SessionID: row.SessionID, OtherSessionID: row.OtherSessionID, OtherBranch: row.OtherBranch,
			State: domain.SameCodeState(row.State), FunctionName: row.FunctionName, File: row.File,
			IsTold: row.IsTold, IsOtherTold: row.IsOtherTold, IsAsked: row.IsAsked, CreatedAt: textTime(row.CreatedAt),
		}
	}), nil
}

// Delete forgets a pair; a missing one is not an error.
func (s *SameCodeStore) Delete(ctx context.Context, sessionID, otherSessionID string) error {
	if err := sqlcgen.New(s.db).DeleteSameCodePair(ctx, sqlcgen.DeleteSameCodePairParams{SessionID: sessionID, OtherSessionID: otherSessionID}); err != nil {
		return fmt.Errorf("delete same-code pair: %w", err)
	}
	return nil
}
