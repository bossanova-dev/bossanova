package db

import (
	"context"
	"sync"
	"testing"

	"github.com/recurser/bossd/internal/domain"
)

func TestAccountSyncConcurrentVersionsStayAtomic(t *testing.T) {
	store := NewAgentAccountStore(setupTestDB(t))
	ctx := context.Background()
	a, err := store.Create(ctx, CreateAgentAccountParams{Provider: domain.AgentAccountProviderCodex, Label: "sync"})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for v := int64(1); v <= 20; v++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := store.UpdateSync(ctx, domain.ApplyAgentAccountSync{LocalAgentAccountID: a.ID, SyncedAgentAccountID: "synced", Version: v, DesiredStatus: "disabled", Priority: int(v)})
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	got, err := store.Get(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.SyncVersion != 20 || got.Priority != 20 || got.Status != domain.AgentAccountStatusDisabled || got.SyncedAgentAccountID != "synced" {
		t.Fatalf("account=%+v", got)
	}
	applied, err := store.UpdateSync(ctx, domain.ApplyAgentAccountSync{LocalAgentAccountID: a.ID, Version: 20, DesiredStatus: "active", Priority: 0})
	if err != nil || applied {
		t.Fatalf("duplicate applied=%v err=%v", applied, err)
	}
	got, err = store.Get(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Priority != 20 || got.Status != domain.AgentAccountStatusDisabled {
		t.Fatalf("duplicate overwrote state: %+v", got)
	}
}

func TestAccountSyncIgnoresThirdPartyUpstreamProfile(t *testing.T) {
	store := NewAgentAccountStore(setupTestDB(t))
	ctx := context.Background()
	a, err := store.Create(ctx, CreateAgentAccountParams{
		Provider:        domain.AgentAccountProviderClaude,
		Label:           "deepseek",
		UpstreamName:    "deepseek",
		UpstreamBaseURL: "https://api.deepseek.com/anthropic",
	})
	if err != nil {
		t.Fatal(err)
	}
	applied, err := store.UpdateSync(ctx, domain.ApplyAgentAccountSync{
		LocalAgentAccountID:  a.ID,
		SyncedAgentAccountID: "forged-sync-id",
		Version:              1,
		DesiredStatus:        string(domain.AgentAccountStatusDisabled),
		Priority:             99,
	})
	if err != nil {
		t.Fatalf("UpdateSync: %v", err)
	}
	if applied {
		t.Fatal("UpdateSync applied to third-party upstream profile, want ignored")
	}
	if err := store.SetSync(ctx, a.ID, "forged-sync-id", 1); err != nil {
		t.Fatalf("SetSync: %v", err)
	}
	if err := store.SetCredentialVersion(ctx, a.ID, 1); err == nil {
		t.Fatal("SetCredentialVersion succeeded on third-party upstream profile, want error")
	}
	got, err := store.Get(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.SyncedAgentAccountID != "" || got.SyncVersion != 0 || got.SyncedCredentialVersion != 0 || got.Status != domain.AgentAccountStatusActive || got.Priority != 0 {
		t.Fatalf("third-party upstream profile modified by sync: %+v", got)
	}
}
