package server

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/credsync"
)

const heldProfileReason = "Not synced to your other machines: laptop is offline or runs an older boss; it syncs once every machine is updated and online."

// A profile the sync engine kept local carries its reason in every account
// answer the daemon gives, and loses it once the profile publishes or the
// account is removed. An account nothing holds never carries one.
func TestListedAccountCarriesTheProfileHoldReason_Accounts_AC301505(t *testing.T) {
	ctx := context.Background()
	srv, _ := newAccountServer(t, newFakeCredStore(), nil)
	srv.profileHolds = credsync.NewProfileHolds()
	held := mustAddClaude(t, srv, "vendor", []byte("token-a"))
	plain := mustAddClaude(t, srv, "work", []byte("token-b"))

	reasons := func() map[string]string {
		t.Helper()
		out, err := srv.ListAgentAccounts(ctx, connect.NewRequest(&pb.ListAgentAccountsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for _, a := range out.Msg.Accounts {
			got[a.Id] = a.CredentialSyncHoldReason
		}
		return got
	}

	if got := reasons(); got[held.Id] != "" || got[plain.Id] != "" {
		t.Fatalf("no publish was attempted yet, but accounts carry reasons: %v", got)
	}
	srv.profileHolds.Set(held.Id, heldProfileReason)
	if got := reasons(); got[held.Id] != heldProfileReason || got[plain.Id] != "" {
		t.Fatalf("reasons = %v, want the reason on the held account only", got)
	}
	srv.profileHolds.Clear(held.Id)
	if got := reasons(); got[held.Id] != "" {
		t.Fatalf("a published profile still lists the reason %q", got[held.Id])
	}

	srv.profileHolds.Set(held.Id, heldProfileReason)
	row, err := srv.accounts.Get(ctx, held.Id)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.purgeLocalAgentAccount(ctx, row); err != nil {
		t.Fatal(err)
	}
	if got := srv.profileHolds.Reason(held.Id); got != "" {
		t.Fatalf("a removed account keeps its hold reason %q", got)
	}
}
