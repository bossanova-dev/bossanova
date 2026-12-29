package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/recurser/bossalib/contract/cloud/sqlutil"
	"github.com/recurser/bossd/internal/db/sqlcgen"
	"github.com/recurser/bossd/internal/domain"
)

// SessionMoveStore keeps the last move of each session to or from another
// computer.
type SessionMoveStore struct {
	db *sql.DB
}

// NewSessionMoveStore creates a SQLite-backed SessionMoveStore.
func NewSessionMoveStore(db *sql.DB) *SessionMoveStore { return &SessionMoveStore{db: db} }

// Upsert records m, replacing the session's earlier move. It stamps UpdatedAt,
// and CreatedAt when m has none.
func (s *SessionMoveStore) Upsert(ctx context.Context, m domain.SessionMove) error {
	working, err := json.Marshal(m.WorkingChats)
	if err != nil {
		return fmt.Errorf("encode the chats at work: %w", err)
	}
	now := time.Now()
	if m.CreatedAt.IsZero() {
		m.CreatedAt = now
	}
	if err := sqlcgen.New(s.db).UpsertSessionMove(ctx, sqlcgen.UpsertSessionMoveParams{
		SessionID: m.SessionID, State: string(m.State), PeerDaemonID: m.PeerDaemonID, PeerName: m.PeerName,
		Error: m.Error, WorkingChatsJson: string(working), Manifest: m.Manifest, WorktreePath: m.WorktreePath,
		IsBySleep: m.IsBySleep, ShouldReturn: m.ShouldReturn,
		CreatedAt: sqlutil.FormatTime(m.CreatedAt), UpdatedAt: sqlutil.FormatTime(now),
	}); err != nil {
		return fmt.Errorf("save session move: %w", err)
	}
	return nil
}

// Get returns the session's last move, or domain.ErrNotFound.
func (s *SessionMoveStore) Get(ctx context.Context, sessionID string) (*domain.SessionMove, error) {
	row, err := sqlcgen.New(s.db).GetSessionMove(ctx, sessionID)
	if err != nil {
		return nil, notFound(err)
	}
	m := sessionMoveFromRow(row)
	return &m, nil
}

// List returns every session's last move, the oldest first.
func (s *SessionMoveStore) List(ctx context.Context) ([]domain.SessionMove, error) {
	rows, err := sqlcgen.New(s.db).ListSessionMoves(ctx)
	if err != nil {
		return nil, fmt.Errorf("list session moves: %w", err)
	}
	return mapRows(rows, sessionMoveFromRow), nil
}

// Delete forgets a session's move; a missing one is not an error.
func (s *SessionMoveStore) Delete(ctx context.Context, sessionID string) error {
	if err := sqlcgen.New(s.db).DeleteSessionMove(ctx, sessionID); err != nil {
		return fmt.Errorf("delete session move: %w", err)
	}
	return nil
}

func sessionMoveFromRow(row sqlcgen.SessionMove) domain.SessionMove {
	m := domain.SessionMove{
		SessionID: row.SessionID, State: domain.SessionMoveState(row.State), PeerDaemonID: row.PeerDaemonID,
		PeerName: row.PeerName, Error: row.Error, Manifest: row.Manifest, WorktreePath: row.WorktreePath,
		IsBySleep: row.IsBySleep, ShouldReturn: row.ShouldReturn,
		CreatedAt: textTime(row.CreatedAt), UpdatedAt: textTime(row.UpdatedAt),
	}
	// Losing it only leaves a chat asleep that somebody has to write to.
	_ = json.Unmarshal([]byte(row.WorkingChatsJson), &m.WorkingChats)
	return m
}
