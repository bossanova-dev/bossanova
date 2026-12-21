package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/99designs/keyring"
	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/agentcred"
	server "github.com/recurser/bossd/api/daemon"
	"github.com/recurser/bossd/api/upstream"
	"github.com/recurser/bossd/internal/adapter/accountcred"
	"github.com/recurser/bossd/internal/credsync"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/dbtest"
	"github.com/recurser/bossd/internal/domain"
)

const syncPoolURL = "https://api.deepseek.com/anthropic"

func syncProfileWith(t *testing.T, baseURL, key string, models agentcred.ModelMap) []byte {
	t.Helper()
	p, err := agentcred.NewUpstreamProfile(agentcred.UpstreamProfileInput{
		Name: "deepseek", BaseURL: baseURL, AuthScheme: agentcred.AuthSchemeBearer, APIKey: key, Models: models,
	})
	if err != nil {
		t.Fatal(err)
	}
	blob, err := p.Blob()
	if err != nil {
		t.Fatal(err)
	}
	return blob
}

type syncProfileEnv struct {
	store  *db.SQLiteAgentAccountStore
	creds  *accountcred.Store
	ring   keyring.Keyring
	syncer *daemonCredentialSync
}

func newSyncProfileEnv(t *testing.T) *syncProfileEnv {
	t.Helper()
	store := db.NewAgentAccountStore(dbtest.New(t))
	ring := keyring.NewArrayKeyring(nil)
	creds := accountcred.NewWithKeyring(ring)
	srv := server.New(server.Config{Accounts: store, AccountCredentials: creds, Logger: zerolog.Nop()})
	w := &daemonWiring{accounts: store, accountCreds: creds, srv: srv, streamBus: upstream.NewStreamBus(zerolog.Nop())}
	return &syncProfileEnv{store: store, creds: creds, ring: ring, syncer: &daemonCredentialSync{w: w}}
}

func (e *syncProfileEnv) seedPoolMember(t *testing.T, label string, blob []byte) *domain.AgentAccount {
	t.Helper()
	p, err := agentcred.ParseUpstreamProfile(blob)
	if err != nil {
		t.Fatal(err)
	}
	a, err := e.store.Create(context.Background(), domain.CreateAgentAccountParams{
		Provider: "claude", Label: label, UpstreamName: p.Name, UpstreamBaseURL: p.BaseURL.String(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.creds.Save(a.ID, blob); err != nil {
		t.Fatal(err)
	}
	return a
}

func (e *syncProfileEnv) rowCount(t *testing.T) int {
	t.Helper()
	rows, err := e.store.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return len(rows)
}

func (e *syncProfileEnv) keyringItems(t *testing.T) int {
	t.Helper()
	keys, err := e.ring.Keys()
	if err != nil {
		t.Fatal(err)
	}
	return len(keys)
}

func syncMeta(id, provider string) credsync.AgentAccountMetadata {
	return credsync.AgentAccountMetadata{SyncedAgentAccountID: id, Provider: provider, Label: "peer-" + id, DesiredStatus: "active", Priority: 1, IsInScope: true}
}

func TestCredentialSync_profileAccountsAreReported_Accounts_AC301505(t *testing.T) {
	ctx := context.Background()
	e := newSyncProfileEnv(t)
	anthropic, err := e.store.Create(ctx, domain.CreateAgentAccountParams{Provider: "claude", Label: "work"})
	if err != nil {
		t.Fatal(err)
	}
	blob := syncProfileWith(t, syncPoolURL, "sk-vendor", agentcred.ModelMap{Default: "deepseek-chat"})
	pool := e.seedPoolMember(t, "ds", blob)

	snap, err := e.syncer.w.snapshotAgentAccounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, a := range snap {
		got[a.GetId()] = true
	}
	if len(snap) != 2 || !got[anthropic.ID] || !got[pool.ID] {
		t.Fatalf("snapshot = %v, want both the Anthropic and the pool account", got)
	}
	read, err := e.syncer.Read(ctx, pool.ID)
	if err != nil || string(read) != string(blob) {
		t.Fatalf("Read = %v; want the stored profile for publishing", err)
	}
}

func TestCredentialSync_receivedProfileLandsInItsPoolUnderTheProfileKeyringItem_Accounts_AC301505(t *testing.T) {
	ctx := context.Background()
	e := newSyncProfileEnv(t)
	models := agentcred.ModelMap{Default: "deepseek-chat", Opus: "deepseek-reasoner"}
	blob := syncProfileWith(t, syncPoolURL, "sk-vendor-two", models)

	if err := e.syncer.Install(ctx, syncMeta("sync-ds", "claude"), blob, 1); err != nil {
		t.Fatalf("Install: %v", err)
	}
	local, err := e.syncer.Lookup(ctx, "sync-ds")
	if err != nil {
		t.Fatal(err)
	}
	row, err := e.store.Get(ctx, local.LocalID)
	if err != nil {
		t.Fatal(err)
	}
	if row.UpstreamName != "deepseek" || row.UpstreamBaseURL != syncPoolURL {
		t.Fatalf("row pool = %q %q, want deepseek %s", row.UpstreamName, row.UpstreamBaseURL, syncPoolURL)
	}
	if _, err := e.ring.Get("account-credential-" + row.ID); !errors.Is(err, keyring.ErrKeyNotFound) {
		t.Fatalf("the OAuth keyring item exists for a profile account: %v", err)
	}
	item, err := e.ring.Get("account-upstream-profile-" + row.ID)
	if err != nil {
		t.Fatalf("profile keyring item: %v", err)
	}
	stored, err := agentcred.ParseUpstreamProfile(item.Data)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Name != "deepseek" || stored.BaseURL.String() != syncPoolURL || stored.Scheme != agentcred.AuthSchemeBearer || stored.Models.Resolved() != models.Resolved() {
		t.Fatalf("stored profile lost pool, endpoint, scheme or model map: %+v", stored)
	}
}

func TestCredentialSync_receivedProfileThatDisagreesWithItsPoolStoresNothing_Accounts_AC301505(t *testing.T) {
	ctx := context.Background()
	models := agentcred.ModelMap{Default: "deepseek-chat"}
	cases := map[string][]byte{
		"another endpoint":  syncProfileWith(t, "https://other.example/anthropic", "sk-new", models),
		"another model map": syncProfileWith(t, syncPoolURL, "sk-new", agentcred.ModelMap{Default: "deepseek-other"}),
	}
	for name, incoming := range cases {
		t.Run(name, func(t *testing.T) {
			e := newSyncProfileEnv(t)
			e.seedPoolMember(t, "ds", syncProfileWith(t, syncPoolURL, "sk-old", models))
			rows, items := e.rowCount(t), e.keyringItems(t)

			err := e.syncer.Install(ctx, syncMeta("sync-ds", "claude"), incoming, 1)
			if err == nil {
				t.Fatal("Install accepted a profile that disagrees with its pool")
			}
			if !strings.Contains(err.Error(), `"deepseek"`) || strings.Contains(err.Error(), "sk-new") {
				t.Fatalf("the refusal must name the pool and never the key: %v", err)
			}
			if e.rowCount(t) != rows || e.keyringItems(t) != items {
				t.Fatalf("rows %d->%d, keyring items %d->%d: a refused profile left something behind", rows, e.rowCount(t), items, e.keyringItems(t))
			}
		})
	}
}

func TestCredentialSync_receivedProfileNeedsClaudeAndAValidProfile_Accounts_AC301505(t *testing.T) {
	ctx := context.Background()
	e := newSyncProfileEnv(t)
	blob := syncProfileWith(t, syncPoolURL, "sk-vendor", agentcred.ModelMap{Default: "deepseek-chat"})
	badScheme := []byte(strings.Replace(string(blob), "https://", "http://", 1))
	for name, c := range map[string]struct {
		provider string
		blob     []byte
	}{
		"another provider":     {"codex", blob},
		"an insecure endpoint": {"claude", badScheme},
		"a claude JSON object": {"claude", []byte(`{"claudeAiOauth":{}}`)},
	} {
		t.Run(name, func(t *testing.T) {
			if err := e.syncer.Install(ctx, syncMeta("sync-bad", c.provider), c.blob, 1); err == nil {
				t.Fatal("Install accepted it")
			}
			if e.rowCount(t) != 0 || e.keyringItems(t) != 0 {
				t.Fatal("a refused credential left a row or keyring item")
			}
		})
	}
}

func TestCredentialSync_linkedPoolAccountKeepsItsPoolAndKind_Accounts_AC301505(t *testing.T) {
	ctx := context.Background()
	e := newSyncProfileEnv(t)
	models := agentcred.ModelMap{Default: "deepseek-chat"}
	if err := e.syncer.Install(ctx, syncMeta("sync-ds", "claude"), syncProfileWith(t, syncPoolURL, "sk-v1", models), 1); err != nil {
		t.Fatal(err)
	}
	local, err := e.syncer.Lookup(ctx, "sync-ds")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("a new key in the same pool replaces the old one", func(t *testing.T) {
		if err := e.syncer.Install(ctx, syncMeta("sync-ds", "claude"), syncProfileWith(t, syncPoolURL, "sk-v2", models), 2); err != nil {
			t.Fatalf("Install: %v", err)
		}
		stored, err := e.creds.Load(local.LocalID)
		if err != nil || !strings.Contains(string(stored), "sk-v2") {
			t.Fatalf("stored = %v, want the new key", err)
		}
	})
	t.Run("another endpoint is refused", func(t *testing.T) {
		if err := e.syncer.Install(ctx, syncMeta("sync-ds", "claude"), syncProfileWith(t, "https://other.example/anthropic", "sk-v3", models), 3); err == nil {
			t.Fatal("a linked account moved to another endpoint")
		}
	})
	t.Run("a plain credential never replaces a profile", func(t *testing.T) {
		if err := e.syncer.Install(ctx, syncMeta("sync-ds", "claude"), []byte("sk-ant-oat-plain"), 3); err == nil {
			t.Fatal("an OAuth token replaced a pool account's profile")
		}
		stored, err := e.creds.Load(local.LocalID)
		if err != nil || !strings.Contains(string(stored), "sk-v2") {
			t.Fatalf("stored credential changed: %v", err)
		}
		if _, err := e.ring.Get("account-credential-" + local.LocalID); !errors.Is(err, keyring.ErrKeyNotFound) {
			t.Fatal("an OAuth keyring item now shadows the profile")
		}
	})
}

func TestCredentialSync_noPoolCheckerMeansNoProfileInstall_Accounts_AC301505(t *testing.T) {
	e := newSyncProfileEnv(t)
	e.syncer.w.srv = nil
	blob := syncProfileWith(t, syncPoolURL, "sk-vendor", agentcred.ModelMap{Default: "deepseek-chat"})
	if err := e.syncer.Install(context.Background(), syncMeta("sync-ds", "claude"), blob, 1); err == nil {
		t.Fatal("a profile installed without the pool check")
	}
	if e.rowCount(t) != 0 || e.keyringItems(t) != 0 {
		t.Fatal("a refused profile left a row or keyring item")
	}
}
