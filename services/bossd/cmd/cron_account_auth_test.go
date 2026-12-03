package main

import (
	"context"
	"testing"

	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/dbtest"
	"github.com/recurser/bossd/internal/domain"
)

// TestCronAccountAuthFailuresFailsTheAccount: a refused start leaves the
// account health=failed with the reason recorded, which is what removes it
// from selection and what every account surface renders.
func TestCronAccountAuthFailuresFailsTheAccount(t *testing.T) {
	ctx := context.Background()
	store := db.NewAgentAccountStore(dbtest.New(t))
	acct, err := store.Create(ctx, domain.CreateAgentAccountParams{Provider: "codex", Label: "dave"})
	if err != nil {
		t.Fatal(err)
	}

	reason := "agent start refused the credential: workspace routing discovery unauthorized (401)"
	if err := (cronAgentAccountAuthFailures{accounts: store}).RecordAuthFailure(ctx, acct.ID, reason); err != nil {
		t.Fatalf("RecordAuthFailure: %v", err)
	}
	got, err := store.Get(ctx, acct.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Health != domain.AgentAccountHealthFailed {
		t.Errorf("health = %q, want failed", got.Health)
	}
	if got.LastTestError != reason {
		t.Errorf("last_test_error = %q, want %q", got.LastTestError, reason)
	}
}
