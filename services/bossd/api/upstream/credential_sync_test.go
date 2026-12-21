package upstream

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossd/internal/credsync"
)

// credentialAccountsClientSpy answers the daemon-level account listing and
// records any call to the user-level registry listing, which a daemon token
// cannot reach.
type credentialAccountsClientSpy struct {
	bossanovav1connect.OrchestratorServiceClient
	accounts      []*pb.CredentialAgentAccount
	err           error
	bearer        string
	calls         int
	userListCalls int
	removeReqs    []*pb.RemoveDaemonSyncedAgentAccountRequest
	removeBearer  string
	removeErr     error
}

func (c *credentialAccountsClientSpy) ListCredentialAgentAccounts(_ context.Context, req *connect.Request[pb.ListCredentialAgentAccountsRequest]) (*connect.Response[pb.ListCredentialAgentAccountsResponse], error) {
	c.calls++
	c.bearer = req.Header().Get("Authorization")
	if c.err != nil {
		return nil, c.err
	}
	return connect.NewResponse(&pb.ListCredentialAgentAccountsResponse{Accounts: c.accounts}), nil
}

func (c *credentialAccountsClientSpy) RemoveDaemonSyncedAgentAccount(_ context.Context, req *connect.Request[pb.RemoveDaemonSyncedAgentAccountRequest]) (*connect.Response[pb.RemoveDaemonSyncedAgentAccountResponse], error) {
	c.removeReqs = append(c.removeReqs, req.Msg)
	c.removeBearer = req.Header().Get("Authorization")
	if c.removeErr != nil {
		return nil, c.removeErr
	}
	return connect.NewResponse(&pb.RemoveDaemonSyncedAgentAccountResponse{}), nil
}

func (c *credentialAccountsClientSpy) ListSyncedAgentAccounts(context.Context, *connect.Request[pb.ListSyncedAgentAccountsRequest]) (*connect.Response[pb.ListSyncedAgentAccountsResponse], error) {
	c.userListCalls++
	return nil, connect.NewError(connect.CodePermissionDenied, errors.New("daemon credentials cannot call this procedure"))
}

type deviceListClient struct {
	bossanovav1connect.OrchestratorServiceClient
	devices []*pb.AgentCredentialDevice
	bearer  string
}

func (c *deviceListClient) ListAgentCredentialDevices(_ context.Context, req *connect.Request[pb.ListAgentCredentialDevicesRequest]) (*connect.Response[pb.ListAgentCredentialDevicesResponse], error) {
	c.bearer = req.Header().Get("Authorization")
	return connect.NewResponse(&pb.ListAgentCredentialDevicesResponse{Devices: c.devices}), nil
}

// Credential sync learns which devices open profile blobs from the device
// listing it already makes with the daemon token, never from ListDaemons, which
// that token cannot call. The embedded client is nil, so any other call panics.
func TestCredentialRemoteListDevicesCarriesProfileReadability_Accounts_AC301505(t *testing.T) {
	client := &deviceListClient{devices: []*pb.AgentCredentialDevice{
		{DaemonId: "current", IsUpstreamProfileReadable: true},
		{DaemonId: "older, offline or from an older bosso"},
	}}
	remote := &CredentialRemote{Client: client, Token: func() string { return "daemon-session-token" }}
	got, err := remote.ListDevices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	readable := map[string]bool{}
	for _, d := range got {
		readable[d.DaemonID] = d.IsUpstreamProfileReadable
	}
	if want := map[string]bool{"current": true, "older, offline or from an older bosso": false}; !reflect.DeepEqual(readable, want) {
		t.Fatalf("readable = %v, want %v", readable, want)
	}
	if client.bearer != "Bearer daemon-session-token" {
		t.Fatalf("Authorization = %q, want the daemon session token", client.bearer)
	}
}

func TestCredentialRemoteListsAccountsThroughDaemonProcedure_Accounts_AC223701(t *testing.T) {
	client := &credentialAccountsClientSpy{accounts: []*pb.CredentialAgentAccount{
		{SyncedAgentAccountId: "in", Provider: "claude", Label: "work", DesiredStatus: "active", Priority: 3, IsInScope: true},
		{SyncedAgentAccountId: "out", Provider: "codex", Label: "side", DesiredStatus: "paused", Priority: 1},
	}}
	remote := &CredentialRemote{Client: client, Token: func() string { return "daemon-session-token" }}

	got, err := remote.ListAgentAccounts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if client.calls != 1 || client.userListCalls != 0 {
		t.Fatalf("ListCredentialAgentAccounts calls = %d, ListSyncedAgentAccounts calls = %d; want 1 and 0", client.calls, client.userListCalls)
	}
	if client.bearer != "Bearer daemon-session-token" {
		t.Fatalf("Authorization = %q, want the daemon session token", client.bearer)
	}
	want := []credsync.AgentAccountMetadata{
		{SyncedAgentAccountID: "in", Provider: "claude", Label: "work", DesiredStatus: "active", Priority: 3, IsInScope: true},
		{SyncedAgentAccountID: "out", Provider: "codex", Label: "side", DesiredStatus: "paused", Priority: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("accounts = %+v, want %+v", got, want)
	}
}

func TestCredentialRemoteAccountListingMapsErrors(t *testing.T) {
	client := &credentialAccountsClientSpy{err: connect.NewError(connect.CodeNotFound, errors.New("gone"))}
	remote := &CredentialRemote{Client: client, Token: func() string { return "daemon-session-token" }}
	if _, err := remote.ListAgentAccounts(context.Background()); !errors.Is(err, credsync.ErrNotFound) {
		t.Fatalf("err = %v, want credsync.ErrNotFound", err)
	}
}

func TestCredentialRemoteOpensSealedLabels(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, 32)
	wireRef := &pb.ContentKeyRef{
		ScopeKind:  pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER,
		ScopeId:    "user-1",
		KeyVersion: 1,
	}
	sealLabel := func(provider, label string) *pb.SealedBody {
		t.Helper()
		sealed, err := envelope.Seal(&pb.SyncedAgentAccount{
			Provider: provider,
			Label:    label,
		}, wireRef, syncedAgentAccountIdentityFields, cloudBodySealer{key: key})
		if err != nil {
			t.Fatal(err)
		}
		return sealed.GetSealedBody()
	}

	client := &credentialAccountsClientSpy{accounts: []*pb.CredentialAgentAccount{
		{SyncedAgentAccountId: "sync-1", Provider: "claude", SealedBody: sealLabel("claude", "Work"), DesiredStatus: "active", Priority: 1, IsInScope: true},
		{SyncedAgentAccountId: "sync-2", Provider: "claude", SealedBody: sealLabel("claude", "Personal"), DesiredStatus: "active", Priority: 2, IsInScope: true},
		{SyncedAgentAccountId: "sync-legacy", Provider: "codex", Label: "Legacy", DesiredStatus: "active", Priority: 3, IsInScope: true},
	}}
	keys := &versionedUserContentKeys{
		userID:        "user-1",
		latestVersion: 1,
		versions:      map[uint32][]byte{1: key},
	}
	remote := &CredentialRemote{
		Client:      client,
		Token:       func() string { return "daemon-session-token" },
		ContentKeys: keys,
	}

	got, err := remote.ListAgentAccounts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []credsync.AgentAccountMetadata{
		{SyncedAgentAccountID: "sync-1", Provider: "claude", Label: "Work", DesiredStatus: "active", Priority: 1, IsInScope: true},
		{SyncedAgentAccountID: "sync-2", Provider: "claude", Label: "Personal", DesiredStatus: "active", Priority: 2, IsInScope: true},
		{SyncedAgentAccountID: "sync-legacy", Provider: "codex", Label: "Legacy", DesiredStatus: "active", Priority: 3, IsInScope: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("opened accounts = %+v, want %+v", got, want)
	}

	// Without content keys, sealed labels are marked unavailable while legacy labels still work.
	unkeyed := &CredentialRemote{Client: client, Token: func() string { return "daemon-session-token" }}
	gotUnkeyed, err := unkeyed.ListAgentAccounts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !gotUnkeyed[0].LabelUnavailable || gotUnkeyed[0].Label != "" {
		t.Fatalf("sealed account without key = %+v, want LabelUnavailable=true and empty label", gotUnkeyed[0])
	}
	if gotUnkeyed[2].LabelUnavailable || gotUnkeyed[2].Label != "Legacy" {
		t.Fatalf("legacy account without key = %+v, want Legacy", gotUnkeyed[2])
	}
}

func TestCredentialRemoteRemoveSyncedAgentAccount(t *testing.T) {
	client := &credentialAccountsClientSpy{}
	remote := &CredentialRemote{Client: client, Token: func() string { return "daemon-session-token" }}

	if err := remote.RemoveSyncedAgentAccount(context.Background(), "sync-1", pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON); err != nil {
		t.Fatalf("RemoveSyncedAgentAccount THIS_DAEMON: %v", err)
	}
	if err := remote.RemoveSyncedAgentAccount(context.Background(), "sync-2", pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE); err != nil {
		t.Fatalf("RemoveSyncedAgentAccount EVERYWHERE: %v", err)
	}
	if client.removeBearer != "Bearer daemon-session-token" {
		t.Fatalf("Authorization = %q, want Bearer daemon-session-token", client.removeBearer)
	}
	if len(client.removeReqs) != 2 {
		t.Fatalf("remove requests = %d, want 2", len(client.removeReqs))
	}
	if client.removeReqs[0].GetSyncedAgentAccountId() != "sync-1" || client.removeReqs[0].GetScope() != pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON {
		t.Fatalf("req[0] = %+v", client.removeReqs[0])
	}
	if client.removeReqs[1].GetSyncedAgentAccountId() != "sync-2" || client.removeReqs[1].GetScope() != pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE {
		t.Fatalf("req[1] = %+v", client.removeReqs[1])
	}

	client.removeErr = connect.NewError(connect.CodeNotFound, errors.New("already gone"))
	err := remote.RemoveSyncedAgentAccount(context.Background(), "sync-3", pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON)
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("connect.CodeOf(err) = %v, want NotFound (err=%v)", connect.CodeOf(err), err)
	}
	if !errors.Is(err, credsync.ErrNotFound) {
		t.Fatalf("err = %v, want credsync.ErrNotFound", err)
	}
}
