package main

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"testing"

	"connectrpc.com/connect"
	"github.com/99designs/keyring"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossd/api/upstream"
	"github.com/recurser/bossd/internal/adapter/accountcred"
	"github.com/recurser/bossd/internal/adapter/credmaterialize"
	"github.com/recurser/bossd/internal/credsync"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/dbtest"
	"github.com/recurser/bossd/internal/devicekey"
	"github.com/recurser/bossd/internal/domain"
)

func TestSyncedRefreshCannotBypassMissingCoordination(t *testing.T) {
	ctx := context.Background()
	store := db.NewAgentAccountStore(dbtest.New(t))
	a, err := store.Create(ctx, domain.CreateAgentAccountParams{Provider: "codex", Label: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.SetSync(ctx, a.ID, "synced", 1); err != nil {
		t.Fatal(err)
	}
	gate := daemonRefreshGate{w: &daemonWiring{accounts: store}}
	if _, err = gate.Acquire(ctx, a.ID, make([]byte, 32), "attempt"); credmaterialize.ClassifyRefreshError(err) != credmaterialize.RefreshFailureSyncUnavailable {
		t.Fatalf("synced credential acquired without coordination: %v", err)
	}
	if err = gate.Receive(ctx, a.ID); credmaterialize.ClassifyRefreshError(err) != credmaterialize.RefreshFailureSyncUnavailable {
		t.Fatalf("synced credential received without coordination: %v", err)
	}
	if err = gate.PublishRefresh(ctx, a.ID, nil, nil); credmaterialize.ClassifyRefreshError(err) != credmaterialize.RefreshFailureSyncUnavailable {
		t.Fatalf("synced credential published without coordination: %v", err)
	}
	local, err := store.Create(ctx, domain.CreateAgentAccountParams{Provider: "codex", Label: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if acquired, err := gate.Acquire(ctx, local.ID, make([]byte, 32), "attempt"); err != nil || !acquired {
		t.Fatal("independent local account required cloud coordination")
	}
}

func TestRefreshGateClassifiesTheFailuresOnlyItCanSee_Accounts_AC223401(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want credmaterialize.RefreshFailureClass
	}{
		{"identity not locally pinned", errCredentialIdentityNotPinned, credmaterialize.RefreshFailureIdentityNotPinned},
		{"engine bootstrap not pinned", fmt.Errorf("receive: %w", credsync.ErrBootstrapNotPinned), credmaterialize.RefreshFailureIdentityNotPinned},
		{"device not enrolled", credsync.ErrOwnDeviceUnverified, credmaterialize.RefreshFailureDeviceNotEnrolled},
		{"sync unavailable", errCredentialSyncUnavailable, credmaterialize.RefreshFailureSyncUnavailable},
		{"bosso unavailable", connect.NewError(connect.CodeUnavailable, errors.New("dial")), credmaterialize.RefreshFailureSyncUnreachable},
		{"bosso deadline", connect.NewError(connect.CodeDeadlineExceeded, errors.New("slow")), credmaterialize.RefreshFailureSyncUnreachable},
		{"context deadline", fmt.Errorf("list devices: %w", context.DeadlineExceeded), credmaterialize.RefreshFailureSyncUnreachable},
		{"remote conflict", credsync.ErrConflict, credmaterialize.RefreshFailureCredentialChanged},
		{"credential replaced", credsync.ErrCredentialReplaced, credmaterialize.RefreshFailureCredentialChanged},
		{"version resolution", errors.New("credential sync: no published refresh version"), credmaterialize.RefreshFailureUnclassified},
		{"other connect status", connect.NewError(connect.CodePermissionDenied, errors.New("denied")), credmaterialize.RefreshFailureUnclassified},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyRefreshGateError(tc.err)
			if class := credmaterialize.ClassifyRefreshError(got); class != tc.want {
				t.Fatalf("class = %q, want %q", class, tc.want)
			}
			if !errors.Is(got, tc.err) || got.Error() != tc.err.Error() {
				t.Fatalf("classification changed the error: %v", got)
			}
		})
	}
	if classifyRefreshGateError(nil) != nil {
		t.Fatal("a nil error gained a class")
	}
}

func TestDaemonCredentialSyncInstallRefusesUnavailableSealedLabel(t *testing.T) {
	ctx := context.Background()
	store := db.NewAgentAccountStore(dbtest.New(t))
	syncer := &daemonCredentialSync{w: &daemonWiring{accounts: store}}
	err := syncer.Install(ctx, credsync.AgentAccountMetadata{
		SyncedAgentAccountID: "sync-1",
		Provider:             "claude",
		LabelUnavailable:     true,
		DesiredStatus:        "active",
		Priority:             1,
		IsInScope:            true,
	}, []byte(`{"token":"secret"}`), 1)
	if err == nil {
		t.Fatal("Install succeeded when sealed label was unavailable")
	}
	rows, listErr := store.List(ctx)
	if listErr != nil {
		t.Fatal(listErr)
	}
	if len(rows) != 0 {
		t.Fatalf("accounts = %v, want 0 created rows", rows)
	}
}

type reconnectOrchestratorClient struct {
	bossanovav1connect.OrchestratorServiceClient
	devices    []*pb.AgentCredentialDevice
	accounts   []*pb.CredentialAgentAccount
	generation int64
	seals      map[string][]byte
	getBlobIDs []string
}

func (c *reconnectOrchestratorClient) ListAgentCredentialDevices(context.Context, *connect.Request[pb.ListAgentCredentialDevicesRequest]) (*connect.Response[pb.ListAgentCredentialDevicesResponse], error) {
	return connect.NewResponse(&pb.ListAgentCredentialDevicesResponse{Devices: c.devices}), nil
}

func (c *reconnectOrchestratorClient) GetAgentCredentialKeySeal(context.Context, *connect.Request[pb.GetAgentCredentialKeySealRequest]) (*connect.Response[pb.GetAgentCredentialKeySealResponse], error) {
	if c.generation == 0 {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no key seal"))
	}
	return connect.NewResponse(&pb.GetAgentCredentialKeySealResponse{
		KeyGeneration:       c.generation,
		SealedCredentialKey: c.seals["daemon-1"],
	}), nil
}

func (c *reconnectOrchestratorClient) PutAgentCredentialKeySeals(_ context.Context, req *connect.Request[pb.PutAgentCredentialKeySealsRequest]) (*connect.Response[pb.PutAgentCredentialKeySealsResponse], error) {
	c.generation = req.Msg.GetKeyGeneration()
	for _, seal := range req.Msg.GetSeals() {
		c.seals[seal.GetDaemonId()] = seal.GetSealedCredentialKey()
	}
	return connect.NewResponse(&pb.PutAgentCredentialKeySealsResponse{}), nil
}

func (c *reconnectOrchestratorClient) ListCredentialAgentAccounts(context.Context, *connect.Request[pb.ListCredentialAgentAccountsRequest]) (*connect.Response[pb.ListCredentialAgentAccountsResponse], error) {
	return connect.NewResponse(&pb.ListCredentialAgentAccountsResponse{Accounts: c.accounts}), nil
}

func (c *reconnectOrchestratorClient) GetAgentCredentialBlob(_ context.Context, req *connect.Request[pb.GetAgentCredentialBlobRequest]) (*connect.Response[pb.GetAgentCredentialBlobResponse], error) {
	c.getBlobIDs = append(c.getBlobIDs, req.Msg.GetSyncedAgentAccountId())
	return nil, connect.NewError(connect.CodeNotFound, errors.New("no blob"))
}

type reconnectTrustCache struct {
	pins       map[string]ed25519.PublicKey
	records    map[string]credsync.Device
	seals      map[int64][]byte
	highestGen int64
	pending    *credsync.KeyRotation
}

func (t *reconnectTrustCache) PinnedIdentity(id string) (ed25519.PublicKey, error) {
	if key, ok := t.pins[id]; ok {
		return key, nil
	}
	return nil, credsync.ErrNotFound
}

func (t *reconnectTrustCache) ApprovedDevice(id string) (credsync.Device, error) {
	if d, ok := t.records[id]; ok {
		return d, nil
	}
	return credsync.Device{}, credsync.ErrNotFound
}

func (t *reconnectTrustCache) SaveApprovedDevice(d credsync.Device) error {
	t.records[d.DaemonID] = d
	return nil
}

func (t *reconnectTrustCache) AcceptedKeySeal(gen int64) ([]byte, error) {
	if seal, ok := t.seals[gen]; ok {
		return seal, nil
	}
	return nil, credsync.ErrNotFound
}

func (t *reconnectTrustCache) SaveAcceptedKeySeal(gen int64, seal []byte) error {
	t.seals[gen] = seal
	if gen > t.highestGen {
		t.highestGen = gen
	}
	return nil
}

func (t *reconnectTrustCache) HighestKeyGeneration() (int64, error) { return t.highestGen, nil }
func (t *reconnectTrustCache) PendingRotation() (*credsync.KeyRotation, error) {
	return t.pending, nil
}
func (t *reconnectTrustCache) SavePendingRotation(rot credsync.KeyRotation) error {
	cp := rot
	t.pending = &cp
	return nil
}
func (t *reconnectTrustCache) ClearPendingRotation() error {
	t.pending = nil
	return nil
}

func TestCredentialSyncReconnectSkipsOutOfScope_Accounts_AC304604(t *testing.T) {
	ctx := context.Background()
	store := db.NewAgentAccountStore(dbtest.New(t))
	creds := accountcred.NewWithKeyring(keyring.NewArrayKeyring(nil))

	pub, identityKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	deviceKey, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	approvalSig, err := devicekey.SignApproval(identityKey, devicekey.Approval{
		ApproverDaemonID: "daemon-1",
		DaemonID:         "daemon-1",
		DevicePub:        deviceKey.PublicKey().Bytes(),
	})
	if err != nil {
		t.Fatal(err)
	}

	client := &reconnectOrchestratorClient{
		devices: []*pb.AgentCredentialDevice{{
			DaemonId:           "daemon-1",
			Status:             "enrolled",
			ApprovedByDaemonId: "daemon-1",
			DevicePublicKey:    deviceKey.PublicKey().Bytes(),
			IdentityPublicKey:  pub,
			ApprovalSignature:  approvalSig,
		}},
		accounts: []*pb.CredentialAgentAccount{
			{
				SyncedAgentAccountId: "sync-excluded",
				Provider:             "codex",
				Label:                "excluded-work",
				DesiredStatus:        "active",
				Priority:             1,
				IsInScope:            false,
			},
			{
				SyncedAgentAccountId: "sync-in-scope",
				Provider:             "claude",
				Label:                "active-work",
				DesiredStatus:        "active",
				Priority:             2,
				IsInScope:            true,
			},
		},
		seals: map[string][]byte{},
	}
	remote := &upstream.CredentialRemote{
		Client: client,
		Token:  func() string { return "daemon-token" },
	}
	trust := &reconnectTrustCache{
		pins:    map[string]ed25519.PublicKey{"daemon-1": pub},
		records: map[string]credsync.Device{},
		seals:   map[int64][]byte{},
	}
	syncer := &daemonCredentialSync{
		w:               &daemonWiring{accounts: store, accountCreds: creds},
		remote:          remote,
		daemonID:        "daemon-1",
		userID:          "iss\x00user-1",
		cachedDeviceKey: string(deviceKey.PublicKey().Bytes()),
		loadDeviceKey:   func(string) (*ecdh.PrivateKey, error) { return deviceKey, nil },
	}
	syncer.cachedEngine = credsync.NewEngine(credsync.Config{
		UserID:            syncer.userID,
		DaemonID:          syncer.daemonID,
		BootstrapDaemonID: syncer.daemonID,
		DeviceKey:         deviceKey,
		IdentityKey:       identityKey,
	}, remote, syncer, trust)

	if err := syncer.Reconnect(ctx); err != nil {
		t.Fatalf("Reconnect: %v", err)
	}
	if slices.Contains(client.getBlobIDs, "sync-excluded") {
		t.Fatalf("Reconnect requested blob for out-of-scope account: getBlobIDs=%v", client.getBlobIDs)
	}
	if !slices.Contains(client.getBlobIDs, "sync-in-scope") {
		t.Fatalf("Reconnect did not reach Receive for in-scope sibling: getBlobIDs=%v", client.getBlobIDs)
	}
	rows, err := store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("accounts installed for out-of-scope row = %+v, want none", rows)
	}
}
