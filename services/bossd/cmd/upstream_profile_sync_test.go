package main

import (
	"context"
	"testing"

	"github.com/99designs/keyring"

	"github.com/recurser/bossd/internal/adapter/accountcred"
	"github.com/recurser/bossd/internal/credsync"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/dbtest"
	"github.com/recurser/bossd/internal/domain"
)

var syncProfileBlob = []byte(`{"kind":"anthropic_compatible","name":"deepseek","base_url":"https://api.deepseek.com/anthropic","auth_scheme":"bearer","api_key":"sk-vendor","models":{"default":"deepseek-chat"}}`)

func TestCredentialSync_profileAccountsStayOnTheirDaemon_Accounts_AC301501(t *testing.T) {
	ctx := context.Background()
	store := db.NewAgentAccountStore(dbtest.New(t))
	creds := accountcred.NewWithKeyring(keyring.NewArrayKeyring(nil))
	w := &daemonWiring{accounts: store, accountCreds: creds}
	anthropic, err := store.Create(ctx, domain.CreateAgentAccountParams{Provider: "claude", Label: "work"})
	if err != nil {
		t.Fatal(err)
	}
	deepseek, err := store.Create(ctx, domain.CreateAgentAccountParams{
		Provider: "claude", Label: "ds", UpstreamName: "deepseek", UpstreamBaseURL: "https://api.deepseek.com/anthropic",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := creds.Save(deepseek.ID, syncProfileBlob); err != nil {
		t.Fatal(err)
	}
	syncer := &daemonCredentialSync{w: w}

	t.Run("the inventory snapshot omits them", func(t *testing.T) {
		snap, err := w.snapshotAgentAccounts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(snap) != 1 || snap[0].GetId() != anthropic.ID {
			t.Fatalf("snapshot = %v, want only the Anthropic account", snap)
		}
	})

	t.Run("publishing cannot read their credential", func(t *testing.T) {
		blob, err := syncer.Read(ctx, deepseek.ID)
		if err == nil || blob != nil {
			t.Fatalf("Read = %q, %v; want a refusal and no bytes", blob, err)
		}
	})

	t.Run("a received profile is not installed", func(t *testing.T) {
		err := syncer.Install(ctx, credsync.AgentAccountMetadata{
			SyncedAgentAccountID: "sync-ds", Provider: "claude", Label: "peer-ds",
			DesiredStatus: "active", Priority: 1, IsInScope: true,
		}, syncProfileBlob, 1)
		if err == nil {
			t.Fatal("Install accepted a third-party profile")
		}
		rows, err := store.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 {
			t.Fatalf("accounts = %d, want the 2 seeded rows only", len(rows))
		}
	})
}
