package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/recurser/bossalib/contract/cloud/sqlutil"
	"github.com/recurser/bossd/internal/db/sqlcgen"
	"github.com/recurser/bossd/internal/domain"
)

// ChatHandoverStore keeps which agents a chat ran on before its present one.
type ChatHandoverStore struct {
	db *sql.DB
}

// NewChatHandoverStore creates a SQLite-backed ChatHandoverStore.
func NewChatHandoverStore(db *sql.DB) *ChatHandoverStore { return &ChatHandoverStore{db: db} }

// Create records h, stamped now, and returns it with its id.
func (s *ChatHandoverStore) Create(ctx context.Context, h domain.ChatHandover) (domain.ChatHandover, error) {
	facts, err := json.Marshal(h.Facts)
	if err != nil {
		return h, fmt.Errorf("encode what was handed over: %w", err)
	}
	at := sqlutil.TimeNow()
	h.ID, err = sqlcgen.New(s.db).CreateChatHandover(ctx, sqlcgen.CreateChatHandoverParams{
		ChatID: h.ChatID, FromAgentName: h.FromAgentName, FromProviderSessionID: h.FromProviderSessionID,
		FromAccountID: h.FromAccountID, FromModel: h.FromModel, FromEffort: h.FromEffort,
		ToAgentName: h.ToAgentName, IsAutomatic: h.IsAutomatic, FactsJson: string(facts), CreatedAt: at,
	})
	if err != nil {
		return h, fmt.Errorf("save chat handover: %w", err)
	}
	h.CreatedAt = textTime(at)
	return h, nil
}

// List returns a chat's handovers, oldest first.
func (s *ChatHandoverStore) List(ctx context.Context, chatID string) ([]domain.ChatHandover, error) {
	rows, err := sqlcgen.New(s.db).ListChatHandovers(ctx, chatID)
	if err != nil {
		return nil, fmt.Errorf("list chat handovers: %w", err)
	}
	return mapRows(rows, func(row sqlcgen.ChatHandover) domain.ChatHandover {
		h := domain.ChatHandover{
			ID: row.ID, ChatID: row.ChatID, FromAgentName: row.FromAgentName,
			FromProviderSessionID: row.FromProviderSessionID, FromAccountID: row.FromAccountID,
			FromModel: row.FromModel, FromEffort: row.FromEffort, ToAgentName: row.ToAgentName,
			IsAutomatic: row.IsAutomatic, CreatedAt: textTime(row.CreatedAt),
		}
		// A list this daemon cannot read loses the card's lines, not the chat.
		_ = json.Unmarshal([]byte(row.FactsJson), &h.Facts)
		return h
	}), nil
}

// Delete forgets a handover that did not come about.
func (s *ChatHandoverStore) Delete(ctx context.Context, id int64) error {
	if err := sqlcgen.New(s.db).DeleteChatHandover(ctx, id); err != nil {
		return fmt.Errorf("delete chat handover: %w", err)
	}
	return nil
}
