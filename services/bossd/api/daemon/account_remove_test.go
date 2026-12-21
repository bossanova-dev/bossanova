package server

import (
	"context"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/api/upstream"
	"github.com/recurser/bossd/internal/credsync"
	"github.com/recurser/bossd/internal/db"
)

type syncedRemovalCall struct {
	syncedID string
	scope    pb.SyncedAgentAccountRemovalScope
}

type fakeSyncedAccountRemover struct {
	rec   *eventRecorder
	calls []syncedRemovalCall
	err   error
}

func (f *fakeSyncedAccountRemover) RemoveSyncedAgentAccount(_ context.Context, syncedID string, scope pb.SyncedAgentAccountRemovalScope) error {
	f.calls = append(f.calls, syncedRemovalCall{syncedID: syncedID, scope: scope})
	if f.rec != nil {
		f.rec.record("cloud-remove")
	}
	return f.err
}

func mustSyncAccount(t *testing.T, accts db.AgentAccountStore, localID, syncedID string) {
	t.Helper()
	setter, ok := accts.(interface {
		SetSync(context.Context, string, string, int64) error
	})
	if !ok {
		t.Fatalf("account store %T does not support SetSync", accts)
	}
	if err := setter.SetSync(context.Background(), localID, syncedID, 1); err != nil {
		t.Fatalf("SetSync(%s, %s): %v", localID, syncedID, err)
	}
}

func mustSyncCredentialAccount(t *testing.T, accts db.AgentAccountStore, localID, syncedID string) {
	t.Helper()
	mustSyncAccount(t, accts, localID, syncedID)
	versioner, ok := accts.(interface {
		SetCredentialVersion(context.Context, string, int64) error
	})
	if !ok {
		t.Fatalf("account store %T does not support SetCredentialVersion", accts)
	}
	if err := versioner.SetCredentialVersion(context.Background(), localID, 1); err != nil {
		t.Fatalf("SetCredentialVersion(%s): %v", localID, err)
	}
}

func TestRemoveAgentAccountSyncedScopesAndOrdering_Accounts_AC304601(t *testing.T) {
	cases := []struct {
		name      string
		reqScope  pb.SyncedAgentAccountRemovalScope
		wantScope pb.SyncedAgentAccountRemovalScope
	}{
		{
			name:      "unspecified becomes this_daemon",
			reqScope:  pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_UNSPECIFIED,
			wantScope: pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON,
		},
		{
			name:      "this_daemon passes through",
			reqScope:  pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON,
			wantScope: pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON,
		},
		{
			name:      "everywhere passes through",
			reqScope:  pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE,
			wantScope: pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &eventRecorder{}
			creds := newFakeCredStore()
			creds.deleteHook = func(string) { rec.record("cred-delete") }
			srv, accts := newAccountServer(t, creds, nil)
			srv.accounts = recordingAccountStore{AgentAccountStore: accts, rec: rec}
			purger := &fakeAccountMaterializations{rec: rec}
			srv.accountMaterializations = purger
			remover := &fakeSyncedAccountRemover{rec: rec}
			srv.syncedAccountRemover = remover
			srv.agentAccountsChanged = func() { rec.record("publish") }
			ctx := context.Background()

			acct := mustAddCodex(t, srv, "synced-work", codexAuthBlob("synced-work"))
			mustSyncAccount(t, accts, acct.Id, "sync-acct-1")
			rec.mu.Lock()
			rec.log = nil
			rec.mu.Unlock()

			if _, err := srv.RemoveAgentAccount(ctx, connect.NewRequest(&pb.RemoveAgentAccountRequest{
				Id:    acct.Id,
				Scope: tc.reqScope,
			})); err != nil {
				t.Fatalf("RemoveAgentAccount: %v", err)
			}

			wantCall := syncedRemovalCall{syncedID: "sync-acct-1", scope: tc.wantScope}
			if len(remover.calls) != 1 || remover.calls[0] != wantCall {
				t.Fatalf("cloud calls = %+v, want [%+v]", remover.calls, wantCall)
			}
			wantSteps := []string{"cloud-remove", "purge", "cred-delete", "row-delete", "publish"}
			if got := rec.steps(); !equalSteps(got, wantSteps) {
				t.Fatalf("order = %v, want %v", got, wantSteps)
			}
			if _, ok := creds.blobs[acct.Id]; ok {
				t.Errorf("credential still present after removal")
			}
			if _, err := accts.Get(ctx, acct.Id); err == nil {
				t.Errorf("account row still present after removal")
			}
		})
	}
}

func TestRemoveAgentAccountSyncedCloudErrorLeavesLocalIntact_Accounts_AC304601(t *testing.T) {
	rec := &eventRecorder{}
	creds := newFakeCredStore()
	creds.deleteHook = func(string) { rec.record("cred-delete") }
	srv, accts := newAccountServer(t, creds, nil)
	srv.accounts = recordingAccountStore{AgentAccountStore: accts, rec: rec}
	purger := &fakeAccountMaterializations{rec: rec}
	srv.accountMaterializations = purger
	remover := &fakeSyncedAccountRemover{
		rec: rec,
		err: connect.NewError(connect.CodeDeadlineExceeded, errors.New("upstream dial timeout")),
	}
	srv.syncedAccountRemover = remover
	srv.agentAccountsChanged = func() { rec.record("publish") }
	ctx := context.Background()

	acct := mustAddCodex(t, srv, "offline-work", codexAuthBlob("offline-work"))
	mustSyncAccount(t, accts, acct.Id, "sync-offline-1")
	rec.mu.Lock()
	rec.log = nil
	rec.mu.Unlock()

	_, err := srv.RemoveAgentAccount(ctx, connect.NewRequest(&pb.RemoveAgentAccountRequest{
		Id:    acct.Id,
		Scope: pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE,
	}))
	if got := connect.CodeOf(err); got != connect.CodeUnavailable {
		t.Fatalf("code = %v, want Unavailable (err=%v)", got, err)
	}
	const wantMsg = "could not reach Bossanova Cloud to stop this account syncing back; nothing was removed — retry when connected"
	var cerr *connect.Error
	if !errors.As(err, &cerr) || cerr.Message() != wantMsg {
		t.Fatalf("error message = %q, want %q", err, wantMsg)
	}
	if got := rec.steps(); !equalSteps(got, []string{"cloud-remove"}) {
		t.Fatalf("steps = %v, want [cloud-remove] only", got)
	}
	if len(purger.purges) != 0 {
		t.Errorf("materialization purges = %+v, want none", purger.purges)
	}
	if _, ok := creds.blobs[acct.Id]; !ok {
		t.Errorf("credential deleted after cloud error, want it intact")
	}
	if _, err := accts.Get(ctx, acct.Id); err != nil {
		t.Errorf("account row gone after cloud error: %v", err)
	}
}

func TestRemoveAgentAccountSyncedCloudNotFoundStillPurges_Accounts_AC304601(t *testing.T) {
	rec := &eventRecorder{}
	creds := newFakeCredStore()
	creds.deleteHook = func(string) { rec.record("cred-delete") }
	srv, accts := newAccountServer(t, creds, nil)
	srv.accounts = recordingAccountStore{AgentAccountStore: accts, rec: rec}
	purger := &fakeAccountMaterializations{rec: rec}
	srv.accountMaterializations = purger
	remover := &fakeSyncedAccountRemover{
		rec: rec,
		err: errors.Join(credsync.ErrNotFound, connect.NewError(connect.CodeNotFound, errors.New("already deleted"))),
	}
	srv.syncedAccountRemover = remover
	srv.agentAccountsChanged = func() { rec.record("publish") }
	ctx := context.Background()

	acct := mustAddCodex(t, srv, "gone-cloud", codexAuthBlob("gone-cloud"))
	mustSyncAccount(t, accts, acct.Id, "sync-gone-1")
	rec.mu.Lock()
	rec.log = nil
	rec.mu.Unlock()

	if _, err := srv.RemoveAgentAccount(ctx, connect.NewRequest(&pb.RemoveAgentAccountRequest{
		Id: acct.Id,
	})); err != nil {
		t.Fatalf("RemoveAgentAccount with cloud NotFound: %v", err)
	}
	wantSteps := []string{"cloud-remove", "purge", "cred-delete", "row-delete", "publish"}
	if got := rec.steps(); !equalSteps(got, wantSteps) {
		t.Fatalf("order = %v, want %v", got, wantSteps)
	}
	if _, ok := creds.blobs[acct.Id]; ok {
		t.Errorf("credential still present after NotFound purge")
	}
	if _, err := accts.Get(ctx, acct.Id); err == nil {
		t.Errorf("account row still present after NotFound purge")
	}
}

func TestRemoveAgentAccountSyncedCloudAuthRejectionLeavesLocalIntact_Accounts_AC304601(t *testing.T) {
	cases := []struct {
		name       string
		scope      pb.SyncedAgentAccountRemovalScope
		needsLogin bool
		cloudErr   error
		wantCalls  int
	}{
		{
			name:       "unspecified scope keeps local artifacts intact when daemon needs login",
			scope:      pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_UNSPECIFIED,
			needsLogin: true,
			cloudErr:   errors.New("cloud must not be called while logged out"),
			wantCalls:  0,
		},
		{
			name:       "this_daemon scope keeps local artifacts intact when daemon needs login",
			scope:      pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON,
			needsLogin: true,
			cloudErr:   errors.New("cloud must not be called while logged out"),
			wantCalls:  0,
		},
		{
			name:      "unspecified scope keeps local artifacts intact on cloud Unauthenticated",
			scope:     pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_UNSPECIFIED,
			cloudErr:  connect.NewError(connect.CodeUnauthenticated, errors.New("invalid credentials")),
			wantCalls: 1,
		},
		{
			name:      "this_daemon scope keeps local artifacts intact on cloud Unauthenticated",
			scope:     pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON,
			cloudErr:  connect.NewError(connect.CodeUnauthenticated, errors.New("stale session token")),
			wantCalls: 1,
		},
		{
			name:      "unspecified scope keeps local artifacts intact on cloud PermissionDenied",
			scope:     pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_UNSPECIFIED,
			cloudErr:  connect.NewError(connect.CodePermissionDenied, errors.New("device not approved")),
			wantCalls: 1,
		},
		{
			name:      "this_daemon scope keeps local artifacts intact on cloud PermissionDenied",
			scope:     pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON,
			cloudErr:  connect.NewError(connect.CodePermissionDenied, errors.New("daemon credentials cannot call this procedure")),
			wantCalls: 1,
		},
		{
			name:      "this_daemon scope keeps local artifacts intact on transient cloud Unavailable",
			scope:     pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON,
			cloudErr:  connect.NewError(connect.CodeUnavailable, errors.New("cloud unreachable")),
			wantCalls: 1,
		},
		{
			name:       "everywhere scope refuses when daemon needs login",
			scope:      pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE,
			needsLogin: true,
			wantCalls:  0,
		},
		{
			name:      "everywhere scope refuses on cloud Unauthenticated",
			scope:     pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE,
			cloudErr:  connect.NewError(connect.CodeUnauthenticated, errors.New("invalid credentials")),
			wantCalls: 1,
		},
		{
			name:      "everywhere scope refuses on cloud PermissionDenied",
			scope:     pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE,
			cloudErr:  connect.NewError(connect.CodePermissionDenied, errors.New("device not approved")),
			wantCalls: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &eventRecorder{}
			creds := newFakeCredStore()
			creds.deleteHook = func(string) { rec.record("cred-delete") }
			srv, accts := newAccountServer(t, creds, nil)
			srv.accounts = recordingAccountStore{AgentAccountStore: accts, rec: rec}
			purger := &fakeAccountMaterializations{rec: rec}
			srv.accountMaterializations = purger
			remover := &fakeSyncedAccountRemover{rec: rec, err: tc.cloudErr}
			srv.syncedAccountRemover = remover
			if tc.needsLogin {
				srv.authStateReporter = &stubAuthStateReporter{state: DaemonAuthState{NeedsLogin: true}}
			}
			srv.agentAccountsChanged = func() { rec.record("publish") }
			ctx := context.Background()

			acct := mustAddCodex(t, srv, "auth-reject", codexAuthBlob("auth-reject"))
			mustSyncAccount(t, accts, acct.Id, "sync-auth-1")
			rec.mu.Lock()
			rec.log = nil
			rec.mu.Unlock()

			_, err := srv.RemoveAgentAccount(ctx, connect.NewRequest(&pb.RemoveAgentAccountRequest{
				Id:    acct.Id,
				Scope: tc.scope,
			}))
			if len(remover.calls) != tc.wantCalls {
				t.Fatalf("cloud calls = %d, want %d", len(remover.calls), tc.wantCalls)
			}
			if got := connect.CodeOf(err); got != connect.CodeUnavailable {
				t.Fatalf("code = %v, want Unavailable (err=%v)", got, err)
			}
			if len(purger.purges) != 0 {
				t.Errorf("materialization purges = %+v, want none", purger.purges)
			}
			if _, ok := creds.blobs[acct.Id]; !ok {
				t.Errorf("credential deleted after refusal, want it intact")
			}
			if _, err := accts.Get(ctx, acct.Id); err != nil {
				t.Errorf("account row gone after refusal: %v", err)
			}
		})
	}
}

func TestRemoveAgentAccountSyncedUnauthenticatedNeverPurgesLocally_Accounts_AC304601(t *testing.T) {
	scopes := []struct {
		name  string
		scope pb.SyncedAgentAccountRemovalScope
	}{
		{name: "unspecified", scope: pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_UNSPECIFIED},
		{name: "this_daemon", scope: pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON},
		{name: "everywhere", scope: pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE},
	}

	for _, tc := range scopes {
		t.Run(tc.name, func(t *testing.T) {
			rec := &eventRecorder{}
			creds := newFakeCredStore()
			creds.deleteHook = func(string) { rec.record("cred-delete") }
			srv, accts := newAccountServer(t, creds, nil)
			srv.accounts = recordingAccountStore{AgentAccountStore: accts, rec: rec}
			purger := &fakeAccountMaterializations{rec: rec}
			srv.accountMaterializations = purger
			remover := &fakeSyncedAccountRemover{
				rec: rec,
				err: connect.NewError(connect.CodeUnauthenticated, errors.New("daemon session token expired")),
			}
			srv.syncedAccountRemover = remover
			srv.agentAccountsChanged = func() { rec.record("publish") }
			ctx := context.Background()

			acct := mustAddCodex(t, srv, "stale-session", codexAuthBlob("stale-session"))
			mustSyncAccount(t, accts, acct.Id, "sync-unauth-1")
			rec.mu.Lock()
			rec.log = nil
			rec.mu.Unlock()

			_, err := srv.RemoveAgentAccount(ctx, connect.NewRequest(&pb.RemoveAgentAccountRequest{
				Id:    acct.Id,
				Scope: tc.scope,
			}))
			if got := connect.CodeOf(err); got != connect.CodeUnavailable {
				t.Fatalf("code = %v, want Unavailable (err=%v)", got, err)
			}
			var cerr *connect.Error
			if !errors.As(err, &cerr) || !strings.Contains(cerr.Message(), "sign in again") {
				t.Fatalf("error message = %q, want message advising to sign in again", err)
			}
			if got := rec.steps(); !equalSteps(got, []string{"cloud-remove"}) {
				t.Fatalf("steps = %v, want [cloud-remove] only", got)
			}
			if len(purger.purges) != 0 {
				t.Errorf("materialization purges = %+v, want none", purger.purges)
			}
			if _, ok := creds.blobs[acct.Id]; !ok {
				t.Errorf("credential deleted after Unauthenticated reply, want it intact")
			}
			if _, err := accts.Get(ctx, acct.Id); err != nil {
				t.Errorf("account row gone after Unauthenticated reply: %v", err)
			}
		})
	}
}

func TestRemoveAgentAccountSyncedUnknownScopeRejected_Accounts_AC304601(t *testing.T) {
	creds := newFakeCredStore()
	srv, accts := newAccountServer(t, creds, nil)
	purger := &fakeAccountMaterializations{}
	srv.accountMaterializations = purger
	remover := &fakeSyncedAccountRemover{}
	srv.syncedAccountRemover = remover
	ctx := context.Background()

	acct := mustAddCodex(t, srv, "bad-scope", codexAuthBlob("bad-scope"))
	mustSyncAccount(t, accts, acct.Id, "sync-bad-1")

	_, err := srv.RemoveAgentAccount(ctx, connect.NewRequest(&pb.RemoveAgentAccountRequest{
		Id:    acct.Id,
		Scope: pb.SyncedAgentAccountRemovalScope(99),
	}))
	if got := connect.CodeOf(err); got != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument (err=%v)", got, err)
	}
	if len(remover.calls) != 0 {
		t.Errorf("cloud calls = %+v, want none", remover.calls)
	}
	if len(purger.purges) != 0 {
		t.Errorf("purges = %+v, want none", purger.purges)
	}
	if _, ok := creds.blobs[acct.Id]; !ok {
		t.Errorf("credential removed on invalid scope")
	}
	if _, err := accts.Get(ctx, acct.Id); err != nil {
		t.Errorf("account row removed on invalid scope: %v", err)
	}
}

func TestRemoveAgentAccountUnsyncedNeverCallsCloud_Accounts_AC304601(t *testing.T) {
	rec := &eventRecorder{}
	creds := newFakeCredStore()
	creds.deleteHook = func(string) { rec.record("cred-delete") }
	srv, accts := newAccountServer(t, creds, nil)
	srv.accounts = recordingAccountStore{AgentAccountStore: accts, rec: rec}
	purger := &fakeAccountMaterializations{rec: rec}
	srv.accountMaterializations = purger
	remover := &fakeSyncedAccountRemover{rec: rec, err: errors.New("cloud should not be called")}
	srv.syncedAccountRemover = remover
	srv.agentAccountsChanged = func() { rec.record("publish") }
	ctx := context.Background()

	acct := mustAddCodex(t, srv, "local-only", codexAuthBlob("local-only"))
	rec.mu.Lock()
	rec.log = nil
	rec.mu.Unlock()

	if _, err := srv.RemoveAgentAccount(ctx, connect.NewRequest(&pb.RemoveAgentAccountRequest{
		Id:    acct.Id,
		Scope: pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE,
	})); err != nil {
		t.Fatalf("RemoveAgentAccount unsynced: %v", err)
	}
	if len(remover.calls) != 0 {
		t.Fatalf("cloud calls = %+v, want none for unsynced account", remover.calls)
	}
	wantSteps := []string{"purge", "cred-delete", "row-delete", "publish"}
	if got := rec.steps(); !equalSteps(got, wantSteps) {
		t.Fatalf("order = %v, want %v", got, wantSteps)
	}
}

func TestRemoveAgentAccountSyncedWithoutUpstreamPurgesLocally_Accounts_AC304601(t *testing.T) {
	rec := &eventRecorder{}
	creds := newFakeCredStore()
	creds.deleteHook = func(string) { rec.record("cred-delete") }
	srv, accts := newAccountServer(t, creds, nil)
	srv.accounts = recordingAccountStore{AgentAccountStore: accts, rec: rec}
	purger := &fakeAccountMaterializations{rec: rec}
	srv.accountMaterializations = purger
	srv.agentAccountsChanged = func() { rec.record("publish") }
	ctx := context.Background()

	acct := mustAddCodex(t, srv, "no-upstream", codexAuthBlob("no-upstream"))
	mustSyncAccount(t, accts, acct.Id, "sync-no-upstream")
	rec.mu.Lock()
	rec.log = nil
	rec.mu.Unlock()

	if srv.syncedAccountRemover != nil {
		t.Fatalf("syncedAccountRemover should default to nil")
	}
	if _, err := srv.RemoveAgentAccount(ctx, connect.NewRequest(&pb.RemoveAgentAccountRequest{
		Id:    acct.Id,
		Scope: pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON,
	})); err != nil {
		t.Fatalf("RemoveAgentAccount with nil remover: %v", err)
	}
	wantSteps := []string{"purge", "cred-delete", "row-delete", "publish"}
	if got := rec.steps(); !equalSteps(got, wantSteps) {
		t.Fatalf("order = %v, want %v", got, wantSteps)
	}
	if _, ok := creds.blobs[acct.Id]; ok {
		t.Errorf("credential still present after local purge")
	}
	if _, err := accts.Get(ctx, acct.Id); err == nil {
		t.Errorf("account row still present after local purge")
	}
}

func TestPurgeSyncedAgentAccountMatchingPurgesWithoutCallingCloud_Accounts_AC304602(t *testing.T) {
	rec := &eventRecorder{}
	creds := newFakeCredStore()
	creds.deleteHook = func(string) { rec.record("cred-delete") }
	srv, accts := newAccountServer(t, creds, nil)
	srv.accounts = recordingAccountStore{AgentAccountStore: accts, rec: rec}
	purger := &fakeAccountMaterializations{rec: rec}
	srv.accountMaterializations = purger
	remover := &fakeSyncedAccountRemover{rec: rec, err: errors.New("PurgeSyncedAgentAccount must never call cloud")}
	srv.syncedAccountRemover = remover
	srv.agentAccountsChanged = func() { rec.record("publish") }
	ctx := context.Background()

	acct := mustAddCodex(t, srv, "cloud-purge", codexAuthBlob("cloud-purge"))
	mustSyncCredentialAccount(t, accts, acct.Id, "sync-match-1")
	rec.mu.Lock()
	rec.log = nil
	rec.mu.Unlock()

	if err := srv.PurgeSyncedAgentAccount(ctx, acct.Id, "sync-match-1"); err != nil {
		t.Fatalf("PurgeSyncedAgentAccount: %v", err)
	}
	if len(remover.calls) != 0 {
		t.Fatalf("cloud calls = %+v, want none", remover.calls)
	}
	wantSteps := []string{"purge", "cred-delete", "row-delete", "publish"}
	if got := rec.steps(); !equalSteps(got, wantSteps) {
		t.Fatalf("order = %v, want %v", got, wantSteps)
	}
	if _, ok := creds.blobs[acct.Id]; ok {
		t.Errorf("credential still present after PurgeSyncedAgentAccount")
	}
	if _, err := accts.Get(ctx, acct.Id); err == nil {
		t.Errorf("account row still present after PurgeSyncedAgentAccount")
	}
}

func TestPurgeSyncedAgentAccountMissingRowIsNoop_Accounts_AC304602(t *testing.T) {
	rec := &eventRecorder{}
	creds := newFakeCredStore()
	creds.deleteHook = func(string) { rec.record("cred-delete") }
	srv, _ := newAccountServer(t, creds, nil)
	purger := &fakeAccountMaterializations{rec: rec}
	srv.accountMaterializations = purger
	remover := &fakeSyncedAccountRemover{rec: rec}
	srv.syncedAccountRemover = remover
	srv.agentAccountsChanged = func() { rec.record("publish") }

	if err := srv.PurgeSyncedAgentAccount(context.Background(), "missing-id", "sync-1"); err != nil {
		t.Fatalf("PurgeSyncedAgentAccount missing row = %v, want nil", err)
	}
	if got := rec.steps(); len(got) != 0 {
		t.Fatalf("steps = %v, want none", got)
	}
}

func TestPurgeSyncedAgentAccountMismatchedOrUnsyncedIsNoop_Accounts_AC304602(t *testing.T) {
	rec := &eventRecorder{}
	creds := newFakeCredStore()
	creds.deleteHook = func(string) { rec.record("cred-delete") }
	srv, accts := newAccountServer(t, creds, nil)
	srv.accounts = recordingAccountStore{AgentAccountStore: accts, rec: rec}
	purger := &fakeAccountMaterializations{rec: rec}
	srv.accountMaterializations = purger
	remover := &fakeSyncedAccountRemover{rec: rec}
	srv.syncedAccountRemover = remover
	srv.agentAccountsChanged = func() { rec.record("publish") }
	ctx := context.Background()

	synced := mustAddCodex(t, srv, "bound-other", codexAuthBlob("bound-other"))
	mustSyncCredentialAccount(t, accts, synced.Id, "sync-real")
	unsynced := mustAddCodex(t, srv, "local-unsynced", codexAuthBlob("local-unsynced"))
	upstreamRow, err := accts.Create(ctx, db.CreateAgentAccountParams{
		Provider:        "claude",
		Label:           "deepseek-local",
		UpstreamName:    "deepseek",
		UpstreamBaseURL: "https://api.deepseek.com/anthropic",
	})
	if err != nil {
		t.Fatalf("create upstream account: %v", err)
	}
	if err := creds.Save(upstreamRow.ID, []byte(`{"kind":"anthropic_compatible","name":"deepseek","base_url":"https://api.deepseek.com/anthropic","auth_scheme":"bearer","api_key":"sk-vendor"}`)); err != nil {
		t.Fatalf("save upstream cred: %v", err)
	}
	mustSyncAccount(t, accts, upstreamRow.ID, "sync-upstream-real")
	rec.mu.Lock()
	rec.log = nil
	rec.mu.Unlock()

	cases := []struct {
		name     string
		localID  string
		syncedID string
	}{
		{name: "mismatched synced id", localID: synced.Id, syncedID: "sync-other"},
		{name: "empty synced id against synced row", localID: synced.Id, syncedID: ""},
		{name: "non-empty synced id against unsynced row", localID: unsynced.Id, syncedID: "sync-real"},
		{name: "empty synced id against unsynced row", localID: unsynced.Id, syncedID: ""},
		{name: "empty local id", localID: "", syncedID: "sync-real"},
		{name: "third-party upstream profile account with another synced id", localID: upstreamRow.ID, syncedID: "sync-upstream-forged"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := srv.PurgeSyncedAgentAccount(ctx, tc.localID, tc.syncedID); err != nil {
				t.Fatalf("PurgeSyncedAgentAccount(%q, %q) = %v, want nil", tc.localID, tc.syncedID, err)
			}
		})
	}

	if got := rec.steps(); len(got) != 0 {
		t.Fatalf("steps = %v, want none", got)
	}
	for _, id := range []string{synced.Id, unsynced.Id, upstreamRow.ID} {
		if _, ok := creds.blobs[id]; !ok {
			t.Errorf("credential for %s deleted on no-op purge", id)
		}
		if _, err := accts.Get(ctx, id); err != nil {
			t.Errorf("account row for %s deleted on no-op purge: %v", id, err)
		}
	}
}

// A synced third-party profile is purged like any other synced account: the
// registry removal bosso relays must also delete the vendor key on this daemon.
func TestPurgeSyncedAgentAccountPurgesAThirdPartyProfile_Accounts_AC301505(t *testing.T) {
	rec := &eventRecorder{}
	creds := newFakeCredStore()
	creds.deleteHook = func(string) { rec.record("cred-delete") }
	srv, accts := newAccountServer(t, creds, nil)
	srv.accounts = recordingAccountStore{AgentAccountStore: accts, rec: rec}
	srv.accountMaterializations = &fakeAccountMaterializations{rec: rec}
	srv.syncedAccountRemover = &fakeSyncedAccountRemover{rec: rec}
	srv.agentAccountsChanged = func() { rec.record("publish") }
	ctx := context.Background()
	row, err := accts.Create(ctx, db.CreateAgentAccountParams{Provider: "claude", Label: "ds", UpstreamName: "deepseek", UpstreamBaseURL: "https://api.deepseek.com/anthropic"})
	if err != nil {
		t.Fatal(err)
	}
	if err := creds.Save(row.ID, profileBlob(t, "deepseek", deepseekURL, "sk-vendor")); err != nil {
		t.Fatal(err)
	}
	mustSyncCredentialAccount(t, accts, row.ID, "sync-ds")
	rec.mu.Lock()
	rec.log = nil
	rec.mu.Unlock()

	if err := srv.PurgeSyncedAgentAccount(ctx, row.ID, "sync-ds"); err != nil {
		t.Fatalf("PurgeSyncedAgentAccount: %v", err)
	}
	if _, ok := creds.blobs[row.ID]; ok {
		t.Error("vendor key still present after purge")
	}
	if _, err := accts.Get(ctx, row.ID); err == nil {
		t.Error("account row still present after purge")
	}
	if got := rec.steps(); !equalSteps(got, []string{"purge", "cred-delete", "row-delete", "publish"}) {
		t.Errorf("order = %v", got)
	}
}

func TestPurgeSyncedAgentAccountVersionZeroPurges_Accounts_AC304602(t *testing.T) {
	rec := &eventRecorder{}
	creds := newFakeCredStore()
	creds.deleteHook = func(string) { rec.record("cred-delete") }
	srv, accts := newAccountServer(t, creds, nil)
	srv.accounts = recordingAccountStore{AgentAccountStore: accts, rec: rec}
	purger := &fakeAccountMaterializations{rec: rec}
	srv.accountMaterializations = purger
	remover := &fakeSyncedAccountRemover{rec: rec, err: errors.New("PurgeSyncedAgentAccount must never call cloud")}
	srv.syncedAccountRemover = remover
	srv.agentAccountsChanged = func() { rec.record("publish") }
	ctx := context.Background()

	acct := mustAddCodex(t, srv, "synced-v0", codexAuthBlob("synced-v0"))
	mustSyncAccount(t, accts, acct.Id, "sync-v0-1")
	before, err := accts.Get(ctx, acct.Id)
	if err != nil {
		t.Fatalf("get synced account: %v", err)
	}
	if before.SyncedCredentialVersion != 0 {
		t.Fatalf("SyncedCredentialVersion = %d, want 0", before.SyncedCredentialVersion)
	}
	rec.mu.Lock()
	rec.log = nil
	rec.mu.Unlock()

	adapter := &upstream.CommandHandlerAdapter{Commands: srv}
	if err := adapter.PurgeSyncedAgentAccount(ctx, acct.Id, "sync-v0-1"); err != nil {
		t.Fatalf("PurgeSyncedAgentAccount at credential version 0: %v", err)
	}
	if len(remover.calls) != 0 {
		t.Fatalf("cloud calls = %+v, want none", remover.calls)
	}
	wantSteps := []string{"purge", "cred-delete", "row-delete", "publish"}
	if got := rec.steps(); !equalSteps(got, wantSteps) {
		t.Fatalf("order = %v, want %v", got, wantSteps)
	}
	if _, ok := creds.blobs[acct.Id]; ok {
		t.Errorf("credential still present after version-0 PurgeSyncedAgentAccount")
	}
	if _, err := accts.Get(ctx, acct.Id); err == nil {
		t.Errorf("account row still present after version-0 PurgeSyncedAgentAccount")
	}
}

func TestRemoveSyncedAgentAccountCommandAdapterEndToEnd_Accounts_AC304602(t *testing.T) {
	creds := newFakeCredStore()
	srv, accts := newAccountServer(t, creds, nil)
	purger := &fakeAccountMaterializations{}
	srv.accountMaterializations = purger
	remover := &fakeSyncedAccountRemover{}
	srv.syncedAccountRemover = remover
	ctx := context.Background()

	adapter := &upstream.CommandHandlerAdapter{Commands: srv}

	synced := mustAddCodex(t, srv, "adapter-purge", codexAuthBlob("adapter-purge"))
	mustSyncCredentialAccount(t, accts, synced.Id, "sync-adapter-1")

	if err := adapter.PurgeSyncedAgentAccount(ctx, synced.Id, "sync-wrong"); err != nil {
		t.Fatalf("mismatched PurgeSyncedAgentAccount = %v, want nil", err)
	}
	if _, err := accts.Get(ctx, synced.Id); err != nil {
		t.Fatalf("account removed on mismatched synced id: %v", err)
	}
	if len(remover.calls) != 0 {
		t.Fatalf("cloud calls on mismatched purge = %+v, want none", remover.calls)
	}

	if err := adapter.PurgeSyncedAgentAccount(ctx, "missing-local", "sync-adapter-1"); err != nil {
		t.Fatalf("missing row PurgeSyncedAgentAccount = %v, want nil", err)
	}

	if err := adapter.PurgeSyncedAgentAccount(ctx, synced.Id, "sync-adapter-1"); err != nil {
		t.Fatalf("matching PurgeSyncedAgentAccount = %v, want nil", err)
	}
	if len(remover.calls) != 0 {
		t.Fatalf("cloud calls on matching purge = %+v, want none", remover.calls)
	}
	if _, ok := creds.blobs[synced.Id]; ok {
		t.Errorf("credential still present after adapter PurgeSyncedAgentAccount")
	}
	if _, err := accts.Get(ctx, synced.Id); err == nil {
		t.Errorf("account row still present after adapter PurgeSyncedAgentAccount")
	}

	syncedEverywhere := mustAddCodex(t, srv, "adapter-everywhere", codexAuthBlob("adapter-everywhere"))
	mustSyncAccount(t, accts, syncedEverywhere.Id, "sync-adapter-2")
	if err := adapter.RemoveAgentAccount(ctx, syncedEverywhere.Id, pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE); err != nil {
		t.Fatalf("adapter RemoveAgentAccount EVERYWHERE = %v", err)
	}
	if len(remover.calls) != 1 || remover.calls[0].syncedID != "sync-adapter-2" || remover.calls[0].scope != pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE {
		t.Fatalf("cloud remover calls = %+v, want [{sync-adapter-2 EVERYWHERE}]", remover.calls)
	}
}
