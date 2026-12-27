package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossd/api/upstream"
	"github.com/recurser/bossd/internal/credsync"
	"github.com/recurser/bossd/internal/devicekey"
	"github.com/recurser/bossd/internal/domain"
	"google.golang.org/protobuf/proto"
)

// bossoState is what bosso holds for one user's credential distribution: public
// device rows, sealed key boxes and encrypted blobs. It keeps every serialized
// request body a daemon sends, which is what the assertions read.
type bossoState struct {
	devices    []*pb.AgentCredentialDevice
	accounts   []*pb.CredentialAgentAccount
	generation int64
	seals      map[string][]byte
	blobs      map[string]*pb.AgentCredentialBlob
	sent       [][]byte
}

// bossoClient is one daemon's connection to bossoState, as bosso knows the
// caller from its token.
type bossoClient struct {
	bossanovav1connect.OrchestratorServiceClient
	state  *bossoState
	caller string
}

func (s *bossoState) keep(msg proto.Message) {
	wire, err := proto.Marshal(msg)
	if err != nil {
		panic(err)
	}
	s.sent = append(s.sent, wire)
}

func (c *bossoClient) ListAgentCredentialDevices(context.Context, *connect.Request[pb.ListAgentCredentialDevicesRequest]) (*connect.Response[pb.ListAgentCredentialDevicesResponse], error) {
	return connect.NewResponse(&pb.ListAgentCredentialDevicesResponse{Devices: c.state.devices}), nil
}

func (c *bossoClient) GetAgentCredentialKeySeal(context.Context, *connect.Request[pb.GetAgentCredentialKeySealRequest]) (*connect.Response[pb.GetAgentCredentialKeySealResponse], error) {
	if c.state.generation == 0 {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no key seal"))
	}
	return connect.NewResponse(&pb.GetAgentCredentialKeySealResponse{KeyGeneration: c.state.generation, SealedCredentialKey: c.state.seals[c.caller]}), nil
}

func (c *bossoClient) PutAgentCredentialKeySeals(_ context.Context, req *connect.Request[pb.PutAgentCredentialKeySealsRequest]) (*connect.Response[pb.PutAgentCredentialKeySealsResponse], error) {
	c.state.keep(req.Msg)
	c.state.generation = req.Msg.GetKeyGeneration()
	for _, seal := range req.Msg.GetSeals() {
		c.state.seals[seal.GetDaemonId()] = seal.GetSealedCredentialKey()
	}
	return connect.NewResponse(&pb.PutAgentCredentialKeySealsResponse{}), nil
}

func (c *bossoClient) ListCredentialAgentAccounts(context.Context, *connect.Request[pb.ListCredentialAgentAccountsRequest]) (*connect.Response[pb.ListCredentialAgentAccountsResponse], error) {
	return connect.NewResponse(&pb.ListCredentialAgentAccountsResponse{Accounts: c.state.accounts}), nil
}

func (c *bossoClient) GetAgentCredentialBlob(_ context.Context, req *connect.Request[pb.GetAgentCredentialBlobRequest]) (*connect.Response[pb.GetAgentCredentialBlobResponse], error) {
	blob, ok := c.state.blobs[req.Msg.GetSyncedAgentAccountId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no blob"))
	}
	return connect.NewResponse(&pb.GetAgentCredentialBlobResponse{Blob: blob}), nil
}

func (c *bossoClient) PutAgentCredentialBlob(_ context.Context, req *connect.Request[pb.PutAgentCredentialBlobRequest]) (*connect.Response[pb.PutAgentCredentialBlobResponse], error) {
	c.state.keep(req.Msg)
	c.state.blobs[req.Msg.GetBlob().GetSyncedAgentAccountId()] = req.Msg.GetBlob()
	return connect.NewResponse(&pb.PutAgentCredentialBlobResponse{CredentialVersion: req.Msg.GetBlob().GetCredentialVersion()}), nil
}

// Two daemons enrolled for one user, each wired like production: the real
// CredentialRemote over bosso, the real engine, real SQLite and keyring, and the
// real account server for the pool check. Daemon A publishes a profile; daemon
// B, which holds no copy, receives it.
// profileSyncFleet is two daemons enrolled for one user, each wired like
// production: the real CredentialRemote over bosso, the real engine, real SQLite
// and keyring, and the real account server for the pool check. readable names the daemons
// bosso flags is_upstream_profile_readable on the device listing. The fake bosso
// serves no ListDaemons, which a daemon token cannot call.
func profileSyncFleet(t *testing.T, readable ...string) (a *daemonCredentialSync, envA *syncProfileEnv, b *daemonCredentialSync, envB *syncProfileEnv, bosso *bossoState) {
	t.Helper()
	_, identityKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub := identityKey.Public().(ed25519.PublicKey)
	keyA, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyB, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	approve := func(id string, key *ecdh.PrivateKey) []byte {
		sig, err := devicekey.SignApproval(identityKey, devicekey.Approval{ApproverDaemonID: "daemon-a", DaemonID: id, DevicePub: key.PublicKey().Bytes()})
		if err != nil {
			t.Fatal(err)
		}
		return sig
	}
	bosso = &bossoState{
		devices: []*pb.AgentCredentialDevice{
			{DaemonId: "daemon-a", Status: "enrolled", ApprovedByDaemonId: "daemon-a", DevicePublicKey: keyA.PublicKey().Bytes(), IdentityPublicKey: pub, ApprovalSignature: approve("daemon-a", keyA), IsUpstreamProfileReadable: slices.Contains(readable, "daemon-a")},
			{DaemonId: "daemon-b", Status: "enrolled", ApprovedByDaemonId: "daemon-a", DevicePublicKey: keyB.PublicKey().Bytes(), IdentityPublicKey: pub, ApprovalSignature: approve("daemon-b", keyB), IsUpstreamProfileReadable: slices.Contains(readable, "daemon-b")},
		},
		accounts: []*pb.CredentialAgentAccount{{SyncedAgentAccountId: "sync-ds", Provider: "claude", Label: "ds", DesiredStatus: "active", Priority: 1, IsInScope: true}},
		seals:    map[string][]byte{},
		blobs:    map[string]*pb.AgentCredentialBlob{},
	}
	newDaemon := func(id string, key *ecdh.PrivateKey) (*daemonCredentialSync, *syncProfileEnv) {
		e := newSyncProfileEnv(t)
		syncer := &daemonCredentialSync{
			w:               e.syncer.w,
			remote:          &upstream.CredentialRemote{Client: &bossoClient{state: bosso, caller: id}, Token: func() string { return "daemon-token" }},
			daemonID:        id,
			userID:          "iss\x00user-1",
			cachedDeviceKey: string(key.PublicKey().Bytes()),
			loadDeviceKey:   func(string) (*ecdh.PrivateKey, error) { return key, nil },
			holds:           credsync.NewProfileHolds(),
		}
		trust := &reconnectTrustCache{pins: map[string]ed25519.PublicKey{"daemon-a": pub, "daemon-b": pub}, records: map[string]credsync.Device{}, seals: map[int64][]byte{}}
		syncer.cachedEngine = credsync.NewEngine(credsync.Config{UserID: syncer.userID, DaemonID: id, BootstrapDaemonID: "daemon-a", DeviceKey: key, IdentityKey: identityKey, Holds: syncer.holds}, syncer.remote, syncer, trust)
		return syncer, e
	}
	a, envA = newDaemon("daemon-a", keyA)
	b, envB = newDaemon("daemon-b", keyB)

	return a, envA, b, envB, bosso
}

// addSyncedProfile gives daemon A a third-party account already linked to its
// synced registry row, as the account add leaves it before sync publishes it.
func addSyncedProfile(t *testing.T, envA *syncProfileEnv) *domain.AgentAccount {
	t.Helper()
	ctx := context.Background()
	profile := syncProfileWith(t, syncPoolURL, "sk-vendor-sync-wire-key", agentcred.ModelMap{Default: "deepseek-chat"})
	local, err := envA.store.Create(ctx, domain.CreateAgentAccountParams{Provider: "claude", Label: "ds", UpstreamName: "deepseek", UpstreamBaseURL: syncPoolURL})
	if err != nil {
		t.Fatal(err)
	}
	if err := envA.creds.Save(local.ID, profile); err != nil {
		t.Fatal(err)
	}
	if err := envA.store.SetSync(ctx, local.ID, "sync-ds", 1); err != nil {
		t.Fatal(err)
	}
	return local
}

// Two daemons enrolled for one user. Daemon A publishes a profile; daemon B,
// which holds no copy and reports a current build, receives it.
func TestUpstreamProfileSyncsBetweenDaemonsAndBossoSeesOnlyCiphertext_Accounts_AC301505(t *testing.T) {
	ctx := context.Background()
	a, envA, b, envB, bosso := profileSyncFleet(t, "daemon-a", "daemon-b")
	local := addSyncedProfile(t, envA)
	profile := syncProfileWith(t, syncPoolURL, "sk-vendor-sync-wire-key", agentcred.ModelMap{Default: "deepseek-chat"})
	if err := a.Publish(ctx, "sync-ds", local.ID); err != nil {
		t.Fatalf("daemon a could not publish its profile: %v", err)
	}
	if err := b.Receive(ctx, "sync-ds"); err != nil {
		t.Fatalf("daemon b could not receive the profile: %v", err)
	}
	localB, err := b.Lookup(ctx, "sync-ds")
	if err != nil {
		t.Fatal(err)
	}
	stored, err := envB.creds.Load(localB.LocalID)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stored, profile) {
		t.Fatal("daemon b did not store the exact profile daemon a published")
	}
	rowB, err := envB.store.Get(ctx, localB.LocalID)
	if err != nil {
		t.Fatal(err)
	}
	if rowB.UpstreamName != "deepseek" || rowB.UpstreamBaseURL != syncPoolURL {
		t.Fatalf("daemon b placed the account outside its pool: %q %q", rowB.UpstreamName, rowB.UpstreamBaseURL)
	}

	for _, wire := range bosso.sent {
		for _, secret := range []string{"sk-vendor-sync-wire-key", "api.deepseek.com", "anthropic_compatible"} {
			if bytes.Contains(wire, []byte(secret)) {
				t.Fatalf("a request bound for bosso contains %q", secret)
			}
		}
	}
	ciphertext := bosso.blobs["sync-ds"].GetCiphertext()
	if len(ciphertext) == 0 || !slices.ContainsFunc(bosso.sent, func(w []byte) bool { return bytes.Contains(w, ciphertext) }) {
		t.Fatal("no ciphertext blob reached bosso")
	}
}

// A daemon that bosso does not report as current, whether it is old or merely
// offline, keeps the profile from being published at all, so that daemon's own
// key roll never meets a blob it cannot open. The account keeps working on the
// daemon that added it, and publishes by itself once bosso reports the peer.
func TestUpstreamProfileStaysLocalUntilEveryDaemonIsCurrent_Accounts_AC301505(t *testing.T) {
	ctx := context.Background()
	a, envA, b, _, bosso := profileSyncFleet(t, "daemon-a")
	local := addSyncedProfile(t, envA)
	err := a.Publish(ctx, "sync-ds", local.ID)
	if !errors.Is(err, credsync.ErrProfileHeld) || !strings.Contains(err.Error(), "daemon-b") {
		t.Fatalf("Publish = %v, want the profile held for daemon-b", err)
	}
	if len(bosso.blobs) != 0 {
		t.Fatal("a profile was published while daemon-b could not read it")
	}
	if got := a.holds.Reason(local.ID); !strings.Contains(got, "daemon-b is offline or runs an older Bossanova") {
		t.Fatalf("hold reason for the account list = %q, want it to name daemon-b and the fix", got)
	}
	if _, err := envA.creds.Load(local.ID); err != nil {
		t.Fatalf("the held profile stopped working on the daemon that added it: %v", err)
	}
	for _, wire := range bosso.sent {
		if bytes.Contains(wire, []byte("sk-vendor-sync-wire-key")) {
			t.Fatal("a held profile's key reached a request bound for bosso")
		}
	}

	bosso.devices[1].IsUpstreamProfileReadable = true
	if err := a.Publish(ctx, "sync-ds", local.ID); err != nil {
		t.Fatalf("the profile did not publish once daemon-b was reported current: %v", err)
	}
	if got := a.holds.Reason(local.ID); got != "" {
		t.Fatalf("a published profile still reports the hold %q", got)
	}
	if err := b.Receive(ctx, "sync-ds"); err != nil {
		t.Fatalf("daemon b could not receive the profile: %v", err)
	}
}
