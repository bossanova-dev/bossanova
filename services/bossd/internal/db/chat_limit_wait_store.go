package db

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/recurser/bossalib/contract/cloud/sqlutil"
	"github.com/recurser/bossd/internal/db/sqlcgen"
	"github.com/recurser/bossd/internal/domain"
)

// ChatLimitWaitStore keeps the chats that go on once their usage limit ends.
type ChatLimitWaitStore struct {
	db *sql.DB
}

// NewChatLimitWaitStore creates a SQLite-backed ChatLimitWaitStore.
func NewChatLimitWaitStore(db *sql.DB) *ChatLimitWaitStore { return &ChatLimitWaitStore{db: db} }

// Upsert records w, replacing an earlier wait of the same chat.
func (s *ChatLimitWaitStore) Upsert(ctx context.Context, w domain.ChatLimitWait) error {
	if err := sqlcgen.New(s.db).UpsertChatLimitWait(ctx, sqlcgen.UpsertChatLimitWaitParams{
		AgentSessionID: w.AgentSessionID, SessionID: w.SessionID, ResumeAt: sqlutil.FormatTime(w.ResumeAt),
	}); err != nil {
		return fmt.Errorf("save chat limit wait: %w", err)
	}
	return nil
}

// List returns every wait, the first to end first.
func (s *ChatLimitWaitStore) List(ctx context.Context) ([]domain.ChatLimitWait, error) {
	rows, err := sqlcgen.New(s.db).ListChatLimitWaits(ctx)
	if err != nil {
		return nil, fmt.Errorf("list chat limit waits: %w", err)
	}
	return mapRows(rows, func(row sqlcgen.ChatLimitWait) domain.ChatLimitWait {
		return domain.ChatLimitWait{AgentSessionID: row.AgentSessionID, SessionID: row.SessionID, ResumeAt: textTime(row.ResumeAt)}
	}), nil
}

// Delete forgets a chat's wait; a missing one is not an error.
func (s *ChatLimitWaitStore) Delete(ctx context.Context, agentSessionID string) error {
	if err := sqlcgen.New(s.db).DeleteChatLimitWait(ctx, agentSessionID); err != nil {
		return fmt.Errorf("delete chat limit wait: %w", err)
	}
	return nil
}
