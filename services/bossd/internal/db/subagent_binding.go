package db

import (
	"context"
	"fmt"

	"github.com/recurser/bossalib/contract/cloud/sqlutil"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/db/sqlcgen"
	"github.com/recurser/bossd/internal/domain"
)

var (
	_ SessionSubagentStore = (*SQLiteSessionStore)(nil)
	_ ChatSubagentStore    = (*SQLiteAgentChatStore)(nil)
)

// nullableAccountID stores "" as NULL, so an unbound pool never reads back as
// an account with an empty id.
func nullableAccountID(id string) *string {
	if id == "" {
		return nil
	}
	return &id
}

func (s *SQLiteSessionStore) SetSubagentBinding(ctx context.Context, sessionID string, b models.SubagentBinding) error {
	n, err := sqlcgen.New(s.db).SetSessionSubagentBinding(ctx, sqlcgen.SetSessionSubagentBindingParams{
		SubagentPoolName: b.Pool, SubagentAccountID: nullableAccountID(b.AccountID), SubagentModel: b.Model,
		UpdatedAt: sqlutil.TimeNow(), ID: sessionID,
	})
	if err != nil {
		return fmt.Errorf("update session subagent binding: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("update session subagent binding for session %q: %w", sessionID, domain.ErrNotFound)
	}
	return nil
}

func (s *SQLiteSessionStore) SetSubagentAgentAccountID(ctx context.Context, sessionID, pool, accountID string) (bool, error) {
	n, err := sqlcgen.New(s.db).SetSessionSubagentAccountID(ctx, sqlcgen.SetSessionSubagentAccountIDParams{
		SubagentAccountID: nullableAccountID(accountID), UpdatedAt: sqlutil.TimeNow(), ID: sessionID, SubagentPoolName: pool,
	})
	if err != nil {
		return false, fmt.Errorf("update session subagent account: %w", err)
	}
	return n > 0, nil
}

func (s *SQLiteAgentChatStore) SetSubagentBinding(ctx context.Context, agentSessionID string, b *models.SubagentBinding) error {
	var pool *string
	var model string
	var account *string
	if b != nil {
		pool, model, account = &b.Pool, b.Model, nullableAccountID(b.AccountID)
	}
	n, err := sqlcgen.New(s.db).SetAgentChatSubagentBinding(ctx, sqlcgen.SetAgentChatSubagentBindingParams{
		SubagentPoolName: pool, SubagentAccountID: account, SubagentModel: model, AgentSessionID: agentSessionID,
	})
	if err != nil {
		return fmt.Errorf("update agent_chat subagent binding: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("update agent_chat subagent binding for agent_session_id %q: %w", agentSessionID, domain.ErrNotFound)
	}
	return nil
}

func (s *SQLiteAgentChatStore) SetSubagentAgentAccountID(ctx context.Context, agentSessionID, pool, accountID string) (bool, error) {
	n, err := sqlcgen.New(s.db).SetAgentChatSubagentAccountID(ctx, sqlcgen.SetAgentChatSubagentAccountIDParams{
		SubagentAccountID: nullableAccountID(accountID), AgentSessionID: agentSessionID, SubagentPoolName: &pool,
	})
	if err != nil {
		return false, fmt.Errorf("update agent_chat subagent account: %w", err)
	}
	return n > 0, nil
}
