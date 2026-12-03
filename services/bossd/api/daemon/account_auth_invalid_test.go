package server

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/adapter/dotenv"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"
)

// authInvalidSmoke stands in for the credential maintainer: it records the
// auth_invalid verdict the real smoke path writes for a provider-rejected
// credential, then reports the failure.
type authInvalidSmoke struct {
	store interface {
		RecordAuthCheck(context.Context, string, domain.AuthCheck) error
	}
	outcome domain.AuthCheckOutcome
}

func (f *authInvalidSmoke) Smoke(ctx context.Context, accountID, _ string, _ []byte) error {
	if err := f.store.RecordAuthCheck(ctx, accountID, domain.AuthCheck{Outcome: f.outcome, FailureClass: "auth_invalidated"}); err != nil {
		return err
	}
	return errors.New("credential verification failed: codex auth required: run `codex login`")
}

// TestTestAccountAuthInvalidVerdictFailsHealth pins the delta outage's last
// mile: a test whose verification concluded auth_invalid must leave the row
// health=failed, so every surface reads it as failed rather than "ok?".
// A failure that reached no verdict keeps the health it had.
func TestTestAccountAuthInvalidVerdictFailsHealth(t *testing.T) {
	for _, tc := range []struct {
		outcome domain.AuthCheckOutcome
		want    domain.AgentAccountHealth
	}{
		{domain.AuthCheckOutcomeAuthInvalid, domain.AgentAccountHealthFailed},
		{domain.AuthCheckOutcomeTransient, domain.AgentAccountHealthOK},
	} {
		t.Run(string(tc.outcome), func(t *testing.T) {
			sqlDB := setupServerTestDB(t)
			accts := db.NewAgentAccountStore(sqlDB)
			srv := &Server{environmentOverlay: dotenv.OverlayWithRepo, accounts: accts, accountCreds: newFakeCredStore(), logger: zerolog.Nop()}
			srv.accountSmoke = &authInvalidSmoke{store: accts, outcome: tc.outcome}
			acct := mustAddClaude(t, srv, "rejected", []byte("setup-token"))

			resp, err := srv.TestAgentAccount(context.Background(), connect.NewRequest(&pb.TestAgentAccountRequest{Id: acct.Id}))
			if err != nil {
				t.Fatalf("TestAgentAccount: %v", err)
			}
			got, err := accts.Get(context.Background(), acct.Id)
			if err != nil {
				t.Fatalf("get account: %v", err)
			}
			if got.Health != tc.want {
				t.Errorf("health = %q, want %q", got.Health, tc.want)
			}
			if resp.Msg.GetAccount().GetHealth() != string(tc.want) {
				t.Errorf("response health = %q, want %q", resp.Msg.GetAccount().GetHealth(), tc.want)
			}
		})
	}
}
