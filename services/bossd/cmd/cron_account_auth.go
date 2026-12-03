package main

import (
	"context"
	"fmt"
	"time"

	cronpkg "github.com/recurser/bossd/internal/cron"
	"github.com/recurser/bossd/internal/domain"
)

// cronAgentAccountStore is the slice of the account store a refused start writes.
type cronAgentAccountStore interface {
	Update(ctx context.Context, id string, params domain.UpdateAgentAccountParams) (*domain.AgentAccount, error)
	RecordTestResult(ctx context.Context, id string, okAt *time.Time, testErr string) error
}

// cronAgentAccountAuthFailures fails the health of an account whose credential a
// cron's agent start was refused on, and records why in last_test_error, so
// rotation and binding stop choosing it and every account surface reads it
// as failed. A passing `boss account test` or a reauth restores it.
type cronAgentAccountAuthFailures struct {
	accounts cronAgentAccountStore
}

var _ cronpkg.AgentAccountAuthFailures = cronAgentAccountAuthFailures{}

func (c cronAgentAccountAuthFailures) RecordAuthFailure(ctx context.Context, accountID, reason string) error {
	failed := domain.AgentAccountHealthFailed
	if _, err := c.accounts.Update(ctx, accountID, domain.UpdateAgentAccountParams{Health: &failed}); err != nil {
		return fmt.Errorf("fail account health: %w", err)
	}
	if err := c.accounts.RecordTestResult(ctx, accountID, nil, reason); err != nil {
		return fmt.Errorf("record account failure reason: %w", err)
	}
	return nil
}
