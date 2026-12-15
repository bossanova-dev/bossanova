package upstream

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"slices"
	"testing"

	"connectrpc.com/connect"
	"github.com/99designs/keyring"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossd/internal/contentkeys"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/rs/zerolog"
)

type contentKeysRPC struct {
	bossanovav1connect.OrchestratorServiceClient
	pages        int
	badRecipient bool
	unfoundedOrg bool
	personal     bool
}

func (c *contentKeysRPC) ListContentKeyWraps(_ context.Context, req *connect.Request[pb.ListContentKeyWrapsRequest]) (*connect.Response[pb.ListContentKeyWrapsResponse], error) {
	if req.Header().Get("Authorization") != "Bearer token" {
		return nil, errors.New("authentication missing")
	}
	c.pages++
	recipient := req.Msg.RecipientDeviceId
	if c.badRecipient {
		recipient = "other"
	}
	out := &pb.ListContentKeyWrapsResponse{Wraps: []*pb.ContentKeyWrap{{KeyRef: &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER, ScopeId: "user", KeyVersion: 1}, RecipientDeviceId: recipient}}}
	if req.Msg.PageToken == "" {
		out.NextPageToken = "next"
	}
	return connect.NewResponse(out), nil
}
func (c *contentKeysRPC) PublishContentKeyWraps(context.Context, *connect.Request[pb.PublishContentKeyWrapsRequest]) (*connect.Response[pb.PublishContentKeyWrapsResponse], error) {
	return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("race"))
}
func (c *contentKeysRPC) ListOrganizations(context.Context, *connect.Request[pb.ListOrganizationsRequest]) (*connect.Response[pb.ListOrganizationsResponse], error) {
	out := &pb.ListOrganizationsResponse{}
	if c.personal {
		out.Organizations = append(out.Organizations, &pb.Organization{Id: "personal", IsPersonal: true})
	}
	if c.unfoundedOrg {
		out.Organizations = []*pb.Organization{{Id: "unfounded"}}
	}
	return connect.NewResponse(out), nil
}
func (c *contentKeysRPC) ListOrganizationMemberRosters(context.Context, *connect.Request[pb.ListOrganizationMemberRostersRequest]) (*connect.Response[pb.ListOrganizationMemberRostersResponse], error) {
	return connect.NewResponse(&pb.ListOrganizationMemberRostersResponse{}), nil
}
func (c *contentKeysRPC) ListOrganizationRosterEntries(context.Context, *connect.Request[pb.ListOrganizationRosterEntriesRequest]) (*connect.Response[pb.ListOrganizationRosterEntriesResponse], error) {
	return connect.NewResponse(&pb.ListOrganizationRosterEntriesResponse{}), nil
}
func TestContentKeyRemote(t *testing.T) {
	client := &contentKeysRPC{}
	remote := &ContentKeyRemote{Client: client, Token: func() string { return "token" }}
	wraps, err := remote.List(t.Context(), contentkeys.Scope{Kind: contentkey.ScopeUser, ID: "user"}, "device")
	if err != nil || len(wraps) != 2 || client.pages != 2 {
		t.Fatalf("pagination: %d %d %v", len(wraps), client.pages, err)
	}
	client.badRecipient = true
	if _, err := remote.List(t.Context(), contentkeys.Scope{Kind: contentkey.ScopeUser, ID: "user"}, "device"); err == nil {
		t.Fatal("recipient mismatch accepted")
	}
	if err := remote.Publish(t.Context(), nil); !errors.Is(err, contentkeys.ErrAlreadyExists) {
		t.Fatalf("publish race: %v", err)
	}
}
func TestContentKeyRosterGenesisIdentity_DeviceRoster_AC287101(t *testing.T) {
	_, remote := terminalRosterFixture(t)
	private, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signing := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, 32))
	service, err := deviceroster.New(deviceroster.Config{UserScope: "user", DaemonID: "daemon", IdentityKey: signing, SealingPublicKey: private.PublicKey().Bytes(), Remote: remote, Store: &terminalRosterStore{}, Logger: zerolog.Nop()})
	if err != nil {
		t.Fatal(err)
	}
	source := &ContentKeyRoster{Roster: service, Client: &contentKeysRPC{personal: true}, Token: func() string { return "token" }, UserToken: func() string { return "user-token" }, SigningKey: signing, SealingKey: private}
	snapshot, err := source.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Sessions.PersonalOrganizationID != "personal" || snapshot.Sessions.UserID != "user" || snapshot.Sessions.Repositories["https://github.com/acme/repo"] != "personal" {
		t.Fatal("session scope metadata missing")
	}
	if len(snapshot.Scopes) != 1 || !snapshot.Scopes[0].CanMint || len(snapshot.Scopes[0].Devices) != 1 || !bytes.Equal(snapshot.Scopes[0].Devices[0].SealingKey, private.PublicKey().Bytes()) {
		t.Fatalf("genesis snapshot %+v", snapshot)
	}
	if snapshot.Identity.Account != "user" {
		t.Fatal("identity account unbound")
	}
	source.Client = &contentKeysRPC{unfoundedOrg: true}
	snapshot, err = source.Snapshot(t.Context())
	if err != nil || len(snapshot.Scopes) != 2 || snapshot.Scopes[0].Scope.Kind != contentkey.ScopeUser {
		t.Fatalf("unfounded organization suppressed healthy user scope: %+v %v", snapshot, err)
	}
	if unfounded := snapshot.Scopes[1]; unfounded.Scope != (contentkeys.Scope{Kind: contentkey.ScopeOrganization, ID: "unfounded"}) || unfounded.CanMint || len(unfounded.Devices) != 0 {
		t.Fatalf("unfounded organization is not a keyless scope: %+v", unfounded)
	}
	mismatched, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	source.SealingKey = mismatched
	snapshot, err = source.Snapshot(t.Context())
	if err != nil || snapshot.Scopes[0].CanMint {
		t.Fatalf("mismatched sealing identity can mint: %+v %v", snapshot, err)
	}
	_, legacyRemote := terminalRosterFixture(t)
	legacy, err := deviceroster.New(deviceroster.Config{UserScope: "user", DaemonID: "legacy-daemon", IdentityKey: signing, Remote: legacyRemote, Store: &terminalRosterStore{}, Logger: zerolog.Nop()})
	if err != nil {
		t.Fatal(err)
	}
	source.Roster = legacy
	snapshot, err = source.Snapshot(t.Context())
	if err != nil || snapshot.Scopes[0].CanMint {
		t.Fatalf("legacy genesis without sealing identity can mint: %+v %v", snapshot, err)
	}
}

func TestPreSealingRootDaemonMintsAfterPublishingItsSealingKey_DeviceRoster_AC301402(t *testing.T) {
	cloud, remote := terminalRosterFixture(t)
	private, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signing := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, 32))
	legacy, err := deviceroster.New(deviceroster.Config{UserScope: "user", DaemonID: "daemon", IdentityKey: signing, Remote: remote, Store: &terminalRosterStore{}, Logger: zerolog.Nop()})
	if err != nil {
		t.Fatal(err)
	}
	if err := legacy.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	upgraded, err := deviceroster.New(deviceroster.Config{UserScope: "user", DaemonID: "daemon", IdentityKey: signing, SealingPublicKey: private.PublicKey().Bytes(), Remote: remote, Store: &terminalRosterStore{}, Logger: zerolog.Nop()})
	if err != nil {
		t.Fatal(err)
	}
	source := &ContentKeyRoster{Roster: upgraded, Client: &contentKeysRPC{personal: true}, Token: func() string { return "token" }, UserToken: func() string { return "user-token" }, SigningKey: signing, SealingKey: private}
	snapshot, err := source.Snapshot(t.Context())
	if err != nil || snapshot.Scopes[0].CanMint {
		t.Fatalf("pre-sealing root daemon can mint before publishing: %+v %v", snapshot, err)
	}
	if err := upgraded.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(cloud.records) != 2 {
		t.Fatalf("roster has %d records, want genesis + set_sealing", len(cloud.records))
	}
	snapshot, err = source.Snapshot(t.Context())
	if err != nil || !snapshot.Scopes[0].CanMint || len(snapshot.Scopes[0].Devices) != 1 || !bytes.Equal(snapshot.Scopes[0].Devices[0].SealingKey, private.PublicKey().Bytes()) {
		t.Fatalf("root daemon cannot mint after publishing its sealing key: %+v %v", snapshot, err)
	}
}

func TestContentKeyRosterReportsMissingOwnerAsUnownedUntilEnrolled(t *testing.T) {
	_, remote := terminalRosterFixture(t)
	private, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signing := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, 32))
	owner := deviceroster.Scope{}
	service, err := deviceroster.New(deviceroster.Config{ResolveScope: func() deviceroster.Scope { return owner }, DaemonID: "daemon", IdentityKey: signing, SealingPublicKey: private.PublicKey().Bytes(), Remote: remote, Store: &terminalRosterStore{}, Logger: zerolog.Nop()})
	if err != nil {
		t.Fatal(err)
	}
	ring := keyring.NewArrayKeyring(nil)
	source := &ContentKeyRoster{Roster: service, Client: &contentKeysRPC{personal: true}, Token: func() string { return "token" }, UserToken: func() string { return "user-token" }, SigningKey: signing, SealingKey: private, Pins: &ContentKeyPinStore{Ring: ring, Namespace: "daemon"}}
	if _, err := source.Snapshot(t.Context()); !errors.Is(err, contentkeys.ErrUnowned) {
		t.Fatalf("never-enrolled missing owner = %v, want ErrUnowned", err)
	}
	owner = deviceroster.Scope{UserID: "user", AccountScope: "user"}
	if _, err := source.Snapshot(t.Context()); err != nil {
		t.Fatal(err)
	}
	owner = deviceroster.Scope{}
	if _, err := source.Snapshot(t.Context()); err == nil || errors.Is(err, contentkeys.ErrUnowned) {
		t.Fatalf("enrolled device lost its owner and reported %v", err)
	}
	source.Pins = &ContentKeyPinStore{Ring: ring, Namespace: "daemon"}
	if _, err := source.Snapshot(t.Context()); err == nil || errors.Is(err, contentkeys.ErrUnowned) {
		t.Fatalf("restarted enrolled device reported %v", err)
	}
	source.Pins = nil
	if _, err := source.Snapshot(t.Context()); err == nil || errors.Is(err, contentkeys.ErrUnowned) {
		t.Fatalf("device without an enrollment store reported %v", err)
	}
}

func TestContentKeyPinsPersistAndSeparateAccounts(t *testing.T) {
	ring := keyring.NewArrayKeyring(nil)
	store := &ContentKeyPinStore{Ring: ring, Namespace: "daemon"}
	pins := ContentKeyPins{Organizations: map[string]orgroster.Head{"org": {Seq: 4, Hash: [32]byte{4}}}, Users: map[string]core.Head{"member": {Seq: 3, Hash: [32]byte{3}}}}
	if err := store.Set("account", pins); err != nil {
		t.Fatal(err)
	}
	reloaded := &ContentKeyPinStore{Ring: ring, Namespace: "daemon"}
	got, err := reloaded.Get("account")
	if err != nil || got.Organizations["org"] != pins.Organizations["org"] || got.Users["member"] != pins.Users["member"] {
		t.Fatalf("pins did not survive restart: %+v %v", got, err)
	}
	for _, other := range []*ContentKeyPinStore{store, {Ring: ring, Namespace: "other-daemon"}} {
		got, err := other.Get("other-account")
		if err != nil || len(got.Organizations) > 0 || len(got.Users) > 0 {
			t.Fatalf("cross-account pin leak %+v %v", got, err)
		}
	}
	if err := ring.Set(keyring.Item{Key: store.key("account"), Data: []byte("invalid")}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get("account"); err == nil {
		t.Fatal("corrupt pin accepted")
	}
}

func (c *contentKeysRPC) ListRepoOrganizations(_ context.Context, req *connect.Request[pb.ListRepoOrganizationsRequest]) (*connect.Response[pb.ListRepoOrganizationsResponse], error) {
	if req.Header().Get("Authorization") != "Bearer user-token" {
		return nil, errors.New("user auth missing")
	}
	return connect.NewResponse(&pb.ListRepoOrganizationsResponse{Mappings: []*pb.RepoOrganizationMapping{{OrganizationId: req.Msg.OrganizationId, RepoOriginUrl: "https://github.com/acme/repo"}}}), nil
}

func TestContentKeyHeldScopesPersistAndSeparateAccounts(t *testing.T) {
	ring := keyring.NewArrayKeyring(nil)
	store := &ContentKeyPinStore{Ring: ring, Namespace: "daemon"}
	team := contentkeys.Scope{Kind: contentkey.ScopeOrganization, ID: "org"}
	user := contentkeys.Scope{Kind: contentkey.ScopeUser, ID: "user"}
	if err := store.MarkHeldScopes("account", []contentkeys.Scope{team}); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkHeldScopes("account", []contentkeys.Scope{user, team}); err != nil {
		t.Fatal(err)
	}
	reloaded := &ContentKeyPinStore{Ring: ring, Namespace: "daemon"}
	got, err := reloaded.HeldScopes("account")
	if err != nil || len(got) != 2 || got[0] != team || got[1] != user {
		t.Fatalf("held scopes did not survive restart: %+v %v", got, err)
	}
	for _, other := range []*ContentKeyPinStore{store, {Ring: ring, Namespace: "other-daemon"}} {
		if got, err := other.HeldScopes("other-account"); err != nil || len(got) > 0 {
			t.Fatalf("cross-account held scope leak %+v %v", got, err)
		}
	}
	if err := ring.Set(keyring.Item{Key: store.heldKey("account"), Data: []byte("invalid")}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.HeldScopes("account"); err == nil {
		t.Fatal("corrupt held scopes accepted")
	}
}

func TestAddContentDeviceDeniesHostedServiceSigning(t *testing.T) {
	scope := contentkeys.ScopeRoster{}
	gwPub := make(ed25519.PublicKey, ed25519.PublicKeySize)
	gwPub[0] = 0x42
	gwSeal := bytes.Repeat([]byte{0x24}, core.SealingKeySize)
	addContentDevice(&scope, core.Device{
		ID:         "dev_gw",
		Kind:       core.DeviceKindHostedService,
		SigningPub: gwPub,
		SealingPub: gwSeal,
		Active:     true,
	}, true)
	if len(scope.Devices) != 1 {
		t.Fatalf("devices = %d, want 1", len(scope.Devices))
	}
	got := scope.Devices[0]
	if got.CanWrap {
		t.Fatalf("hosted-service CanWrap = true, want false")
	}
	if len(got.SigningKey) != 0 {
		t.Fatalf("hosted-service SigningKey length = %d, want 0", len(got.SigningKey))
	}
	if !bytes.Equal(got.SealingKey, gwSeal) {
		t.Fatalf("hosted-service SealingKey not preserved for wrapping")
	}
}

type sharedGatewayOrgRPC struct {
	bossanovav1connect.OrchestratorServiceClient
	orgRecords []orgroster.Record
	members    []*pb.OrganizationMemberRoster
}

func (c *sharedGatewayOrgRPC) ListOrganizations(context.Context, *connect.Request[pb.ListOrganizationsRequest]) (*connect.Response[pb.ListOrganizationsResponse], error) {
	return connect.NewResponse(&pb.ListOrganizationsResponse{
		Organizations: []*pb.Organization{{Id: "org-shared"}},
	}), nil
}

func (c *sharedGatewayOrgRPC) ListRepoOrganizations(context.Context, *connect.Request[pb.ListRepoOrganizationsRequest]) (*connect.Response[pb.ListRepoOrganizationsResponse], error) {
	return connect.NewResponse(&pb.ListRepoOrganizationsResponse{}), nil
}

func (c *sharedGatewayOrgRPC) ListOrganizationRosterEntries(context.Context, *connect.Request[pb.ListOrganizationRosterEntriesRequest]) (*connect.Response[pb.ListOrganizationRosterEntriesResponse], error) {
	out := &pb.ListOrganizationRosterEntriesResponse{}
	for _, r := range c.orgRecords {
		out.Entries = append(out.Entries, &pb.OrganizationRosterEntry{Entry: r.Entry, Signature: r.Signature})
	}
	if len(c.orgRecords) > 0 {
		h := orgroster.EntryHash(c.orgRecords[len(c.orgRecords)-1].Entry)
		out.Head = &pb.OrganizationRosterHead{OrganizationId: "org-shared", Seq: uint64(len(c.orgRecords) - 1), EntryHash: h[:]}
	}
	return connect.NewResponse(out), nil
}

func (c *sharedGatewayOrgRPC) ListOrganizationMemberRosters(context.Context, *connect.Request[pb.ListOrganizationMemberRostersRequest]) (*connect.Response[pb.ListOrganizationMemberRostersResponse], error) {
	return connect.NewResponse(&pb.ListOrganizationMemberRostersResponse{Rosters: c.members}), nil
}

type staticOwnerRoster struct {
	roster *core.Roster
	scope  deviceroster.Scope
}

func (s *staticOwnerRoster) SyncVerifiedRoster(context.Context) (*core.Roster, deviceroster.Scope, error) {
	return s.roster, s.scope, nil
}

type atomicMemoryWrapRemote struct {
	wraps    map[contentkeys.Scope]map[string]map[uint32]contentkey.WrappedKey
	rotation map[string]contentkeys.Rotation
}

func newAtomicMemoryWrapRemote() *atomicMemoryWrapRemote {
	return &atomicMemoryWrapRemote{
		wraps:    make(map[contentkeys.Scope]map[string]map[uint32]contentkey.WrappedKey),
		rotation: make(map[string]contentkeys.Rotation),
	}
}

func (r *atomicMemoryWrapRemote) List(_ context.Context, scope contentkeys.Scope, deviceID string) ([]contentkey.WrappedKey, error) {
	var out []contentkey.WrappedKey
	for _, w := range r.wraps[scope][deviceID] {
		out = append(out, w)
	}
	return out, nil
}

func (r *atomicMemoryWrapRemote) Publish(_ context.Context, wraps []contentkey.WrappedKey) error {
	// Mirror SQLContentKeyWrapStore.Create: duplicate (scope, version, recipient) with
	// distinct wrap bytes conflicts and rolls back the entire atomic batch.
	type key struct {
		scope     contentkeys.Scope
		version   uint32
		recipient string
	}
	seen := make(map[key]contentkey.WrappedKey, len(wraps))
	for _, w := range wraps {
		s := contentkeys.Scope{Kind: w.Ref.ScopeKind, ID: w.Ref.ScopeID}
		k := key{scope: s, version: w.Ref.Version, recipient: w.RecipientDeviceID}
		if prev, dup := seen[k]; dup {
			if prev.SignerDeviceID != w.SignerDeviceID || !bytes.Equal(prev.Box, w.Box) || !bytes.Equal(prev.Signature, w.Signature) {
				return contentkeys.ErrAlreadyExists
			}
			continue
		}
		if existing, exists := r.wraps[s][w.RecipientDeviceID][w.Ref.Version]; exists {
			if existing.SignerDeviceID != w.SignerDeviceID || !bytes.Equal(existing.Box, w.Box) || !bytes.Equal(existing.Signature, w.Signature) {
				return contentkeys.ErrAlreadyExists
			}
			continue
		}
		seen[k] = w
	}
	for k, w := range seen {
		if r.wraps[k.scope] == nil {
			r.wraps[k.scope] = make(map[string]map[uint32]contentkey.WrappedKey)
		}
		if r.wraps[k.scope][k.recipient] == nil {
			r.wraps[k.scope][k.recipient] = make(map[uint32]contentkey.WrappedKey)
		}
		r.wraps[k.scope][k.recipient][k.version] = w
		if k.scope.Kind == contentkey.ScopeOrganization {
			rot := r.rotation[k.scope.ID]
			if k.version > rot.Latest {
				rot.Latest = k.version
				rot.Due = false
				r.rotation[k.scope.ID] = rot
			}
		}
	}
	return nil
}

func (r *atomicMemoryWrapRemote) Rotation(_ context.Context, orgID string) (contentkeys.Rotation, error) {
	return r.rotation[orgID], nil
}

func memberWireRoster(t *testing.T, userID string, records []core.Record) (*core.Roster, *pb.OrganizationMemberRoster) {
	t.Helper()
	verified, err := core.Verify(userID, records, nil)
	if err != nil {
		t.Fatal(err)
	}
	entries := make([]*pb.DeviceRosterEntry, 0, len(records))
	for i, rec := range records {
		h := core.EntryHash(rec.Entry)
		entries = append(entries, &pb.DeviceRosterEntry{
			Seq:       uint64(i),
			Entry:     rec.Entry,
			Signature: rec.Signature,
			EntryHash: h[:],
		})
	}
	head := verified.Head()
	return verified, &pb.OrganizationMemberRoster{
		UserId:  userID,
		Entries: entries,
		Head:    &pb.DeviceRosterHead{Seq: head.Seq, EntryHash: head.Hash[:]},
	}
}

func TestContentKeyRosterSharedHostedServiceInOrganization(t *testing.T) {
	ownerSign := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x51}, 32))
	ownerPub := ownerSign.Public().(ed25519.PublicKey)
	ownerDevID, err := core.DeviceID(ownerPub)
	if err != nil {
		t.Fatal(err)
	}
	ownerSeal, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{0x52}, 32))
	if err != nil {
		t.Fatal(err)
	}

	teammateSign := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x61}, 32))
	teammatePub := teammateSign.Public().(ed25519.PublicKey)
	teammateDevID, err := core.DeviceID(teammatePub)
	if err != nil {
		t.Fatal(err)
	}
	teammateSeal, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{0x62}, 32))
	if err != nil {
		t.Fatal(err)
	}

	gwSign := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x71}, 32))
	gwPub := gwSign.Public().(ed25519.PublicKey)
	gwDevID, err := core.DeviceID(gwPub)
	if err != nil {
		t.Fatal(err)
	}
	gwSealKey, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{0x72}, 32))
	if err != nil {
		t.Fatal(err)
	}
	gwSeal := gwSealKey.PublicKey().Bytes()

	ownerGen, err := core.Sign(core.Entry{
		UserScope: "owner", Kind: core.KindGenesis, DeviceID: ownerDevID, DeviceKind: core.DeviceKindDaemon,
		SigningPub: ownerPub, SealingPub: ownerSeal.PublicKey().Bytes(), Signer: ownerDevID, CreatedAt: 1,
	}, ownerSign)
	if err != nil {
		t.Fatal(err)
	}
	ownerPrev := core.EntryHash(ownerGen.Entry)
	ownerAddGW, err := core.Sign(core.Entry{
		UserScope: "owner", Seq: 1, PrevHash: ownerPrev[:], Kind: core.KindAdd, DeviceID: gwDevID, DeviceKind: core.DeviceKindHostedService,
		SigningPub: gwPub, SealingPub: gwSeal, Signer: ownerDevID, CreatedAt: 2,
	}, ownerSign)
	if err != nil {
		t.Fatal(err)
	}

	teamGen, err := core.Sign(core.Entry{
		UserScope: "teammate", Kind: core.KindGenesis, DeviceID: teammateDevID, DeviceKind: core.DeviceKindDaemon,
		SigningPub: teammatePub, SealingPub: teammateSeal.PublicKey().Bytes(), Signer: teammateDevID, CreatedAt: 1,
	}, teammateSign)
	if err != nil {
		t.Fatal(err)
	}
	teamPrev := core.EntryHash(teamGen.Entry)
	teamAddGW, err := core.Sign(core.Entry{
		UserScope: "teammate", Seq: 1, PrevHash: teamPrev[:], Kind: core.KindAdd, DeviceID: gwDevID, DeviceKind: core.DeviceKindHostedService,
		SigningPub: gwPub, SealingPub: gwSeal, Signer: teammateDevID, CreatedAt: 2,
	}, teammateSign)
	if err != nil {
		t.Fatal(err)
	}

	ownerRecords := []core.Record{ownerGen, ownerAddGW}
	teamRecords := []core.Record{teamGen, teamAddGW}
	ownerRoster, ownerWire := memberWireRoster(t, "owner", ownerRecords)
	teamRoster, teamWire := memberWireRoster(t, "teammate", teamRecords)

	ownerRoot := ownerRoster.GenesisHash()
	teamRoot := teamRoster.GenesisHash()
	foundOrg, err := orgroster.Sign(orgroster.Entry{
		OrganizationID: "org-shared", Kind: orgroster.KindFound,
		Subject:   orgroster.Subject{UserID: "owner", Role: orgroster.RoleAdmin, RosterRoot: ownerRoot[:]},
		CreatedAt: 1, SignerUserID: "owner", SignerDeviceID: ownerDevID,
	}, ownerSign)
	if err != nil {
		t.Fatal(err)
	}
	foundHash := orgroster.EntryHash(foundOrg.Entry)
	addTeamOrg, err := orgroster.Sign(orgroster.Entry{
		OrganizationID: "org-shared", Seq: 1, PrevHash: foundHash[:], Kind: orgroster.KindAddMember,
		Subject:   orgroster.Subject{UserID: "teammate", Role: orgroster.RoleMember, RosterRoot: teamRoot[:]},
		CreatedAt: 2, SignerUserID: "owner", SignerDeviceID: ownerDevID,
	}, ownerSign)
	if err != nil {
		t.Fatal(err)
	}

	rpc := &sharedGatewayOrgRPC{
		orgRecords: []orgroster.Record{foundOrg, addTeamOrg},
		members:    []*pb.OrganizationMemberRoster{ownerWire, teamWire},
	}
	ownerState := &staticOwnerRoster{
		roster: ownerRoster,
		scope:  deviceroster.Scope{UserID: "owner", AccountScope: "owner"},
	}
	source := &ContentKeyRoster{
		Roster:     ownerState,
		Client:     rpc,
		Token:      func() string { return "token" },
		UserToken:  func() string { return "user-token" },
		SigningKey: ownerSign,
		SealingKey: ownerSeal,
	}

	// 1. Both active members approved the same hosted gateway: snapshot deduplicates
	// dev_gw, so atomic v1 minting and v2 rotation both succeed.
	snap, err := source.Snapshot(t.Context())
	if err != nil {
		t.Fatalf("Snapshot (both approved): %v", err)
	}
	if len(snap.Scopes) != 2 {
		t.Fatalf("scopes = %d, want 2", len(snap.Scopes))
	}
	orgScope := snap.Scopes[1]
	gwCount := 0
	for _, d := range orgScope.Devices {
		if d.ID == gwDevID {
			gwCount++
		}
	}
	if gwCount != 1 {
		t.Fatalf("gateway count in orgScope.Devices = %d, want 1", gwCount)
	}

	remote := newAtomicMemoryWrapRemote()
	mgr := contentkeys.New(contentkeys.Config{Roster: source, Remote: remote})
	if err := mgr.Sync(t.Context()); err != nil {
		t.Fatalf("Sync v1 mint with shared gateway: %v", err)
	}
	orgKeyScope := contentkeys.Scope{Kind: contentkey.ScopeOrganization, ID: "org-shared"}
	_, ref, ok := mgr.SealingKey(orgKeyScope)
	if !ok || ref.Version != 1 {
		t.Fatalf("SealingKey after v1 mint = (ref=%+v, ok=%t), want v1 ready", ref, ok)
	}

	// Trigger a rotation (e.g. after member removal) while both remaining members share dev_gw.
	rot := remote.rotation["org-shared"]
	rot.Due = true
	remote.rotation["org-shared"] = rot
	if err := mgr.Sync(t.Context()); err != nil {
		t.Fatalf("Sync v2 rotation with shared gateway: %v", err)
	}
	_, ref, ok = mgr.SealingKey(orgKeyScope)
	if !ok || ref.Version != 2 {
		t.Fatalf("SealingKey after v2 rotation = (ref=%+v, ok=%t), want v2 ready", ref, ok)
	}

	// 2. Teammate revokes dev_gw while owner keeps it active: dev_gw stays in Devices
	// and is omitted from Revoked so org sealing remains ready.
	teamAddHash := core.EntryHash(teamAddGW.Entry)
	teamRevokeGW, err := core.Sign(core.Entry{
		UserScope: "teammate", Seq: 2, PrevHash: teamAddHash[:], Kind: core.KindRevoke,
		DeviceID: gwDevID, Signer: teammateDevID, CreatedAt: 3,
	}, teammateSign)
	if err != nil {
		t.Fatal(err)
	}
	_, teamWire = memberWireRoster(t, "teammate", append(teamRecords, teamRevokeGW))
	rpc.members = []*pb.OrganizationMemberRoster{ownerWire, teamWire}

	if err := mgr.Sync(t.Context()); err != nil {
		t.Fatalf("Sync after one member revokes shared gateway: %v", err)
	}
	if _, ref, ok = mgr.SealingKey(orgKeyScope); !ok || ref.Version != 2 {
		t.Fatalf("SealingKey while one member still approves gateway = (ref=%+v, ok=%t), want v2 ready", ref, ok)
	}

	// 3. Owner also revokes dev_gw: no active member approves dev_gw anymore, so dev_gw
	// moves to Revoked and blocks sealing until a new key version excludes it.
	ownerAddHash := core.EntryHash(ownerAddGW.Entry)
	ownerRevokeGW, err := core.Sign(core.Entry{
		UserScope: "owner", Seq: 2, PrevHash: ownerAddHash[:], Kind: core.KindRevoke,
		DeviceID: gwDevID, Signer: ownerDevID, CreatedAt: 3,
	}, ownerSign)
	if err != nil {
		t.Fatal(err)
	}
	ownerRoster, ownerWire = memberWireRoster(t, "owner", append(ownerRecords, ownerRevokeGW))
	ownerState.roster = ownerRoster
	rpc.members = []*pb.OrganizationMemberRoster{ownerWire, teamWire}

	if err := mgr.Sync(t.Context()); err != nil {
		t.Fatalf("Sync after all members revoke shared gateway: %v", err)
	}
	if _, _, ok = mgr.SealingKey(orgKeyScope); ok {
		t.Fatal("SealingKey remained ready after all members revoked shared gateway")
	}
}

func TestContentKeyRosterRejectsConflictingOrgDevices(t *testing.T) {
	t.Parallel()
	ownerSign := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x81}, ed25519.SeedSize))
	ownerPub := ownerSign.Public().(ed25519.PublicKey)
	ownerDevID, err := core.DeviceID(ownerPub)
	if err != nil {
		t.Fatal(err)
	}
	ownerSeal, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{0x82}, 32))
	if err != nil {
		t.Fatal(err)
	}

	// Member user ID sorts lexicographically before "owner" so its roster is visited first.
	attackerSign := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x83}, ed25519.SeedSize))
	attackerPub := attackerSign.Public().(ed25519.PublicKey)
	attackerDevID, err := core.DeviceID(attackerPub)
	if err != nil {
		t.Fatal(err)
	}
	attackerSeal, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{0x84}, 32))
	if err != nil {
		t.Fatal(err)
	}
	hijackSeal, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{0x85}, 32))
	if err != nil {
		t.Fatal(err)
	}

	gwSign := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x86}, ed25519.SeedSize))
	gwPub := gwSign.Public().(ed25519.PublicKey)
	gwDevID, err := core.DeviceID(gwPub)
	if err != nil {
		t.Fatal(err)
	}
	gwSeal, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{0x87}, 32))
	if err != nil {
		t.Fatal(err)
	}

	runCase := func(t *testing.T, ownerEntries []core.Record, attackerAdd core.Entry) {
		t.Helper()
		attackerGen, err := core.Sign(core.Entry{
			UserScope: "aaa-member", Kind: core.KindGenesis, DeviceID: attackerDevID, DeviceKind: core.DeviceKindDaemon,
			SigningPub: attackerPub, SealingPub: attackerSeal.PublicKey().Bytes(), Signer: attackerDevID, CreatedAt: 1,
		}, attackerSign)
		if err != nil {
			t.Fatal(err)
		}
		prev := core.EntryHash(attackerGen.Entry)
		attackerAdd.UserScope = "aaa-member"
		attackerAdd.Seq = 1
		attackerAdd.PrevHash = prev[:]
		attackerAdd.Kind = core.KindAdd
		attackerAdd.Signer = attackerDevID
		attackerAdd.CreatedAt = 2
		addRec, err := core.Sign(attackerAdd, attackerSign)
		if err != nil {
			t.Fatal(err)
		}

		ownerRoster, ownerWire := memberWireRoster(t, "owner", ownerEntries)
		attackerRoster, attackerWire := memberWireRoster(t, "aaa-member", []core.Record{attackerGen, addRec})
		ownerRoot := ownerRoster.GenesisHash()
		attackerRoot := attackerRoster.GenesisHash()

		foundOrg, err := orgroster.Sign(orgroster.Entry{
			OrganizationID: "org-shared", Kind: orgroster.KindFound,
			Subject:   orgroster.Subject{UserID: "owner", Role: orgroster.RoleAdmin, RosterRoot: ownerRoot[:]},
			CreatedAt: 1, SignerUserID: "owner", SignerDeviceID: ownerDevID,
		}, ownerSign)
		if err != nil {
			t.Fatal(err)
		}
		foundHash := orgroster.EntryHash(foundOrg.Entry)
		addMember, err := orgroster.Sign(orgroster.Entry{
			OrganizationID: "org-shared", Seq: 1, PrevHash: foundHash[:], Kind: orgroster.KindAddMember,
			Subject:   orgroster.Subject{UserID: "aaa-member", Role: orgroster.RoleMember, RosterRoot: attackerRoot[:]},
			CreatedAt: 2, SignerUserID: "owner", SignerDeviceID: ownerDevID,
		}, ownerSign)
		if err != nil {
			t.Fatal(err)
		}

		source := &ContentKeyRoster{
			Roster: &staticOwnerRoster{
				roster: ownerRoster,
				scope:  deviceroster.Scope{UserID: "owner", AccountScope: "owner"},
			},
			Client: &sharedGatewayOrgRPC{
				orgRecords: []orgroster.Record{foundOrg, addMember},
				members:    []*pb.OrganizationMemberRoster{ownerWire, attackerWire},
			},
			Token:      func() string { return "token" },
			UserToken:  func() string { return "user-token" },
			SigningKey: ownerSign,
			SealingKey: ownerSeal,
		}
		snap, err := source.Snapshot(t.Context())
		if err != nil {
			t.Fatalf("Snapshot: %v", err)
		}
		for _, scope := range snap.Scopes {
			if scope.Scope.Kind == contentkey.ScopeOrganization && scope.Scope.ID == "org-shared" && (scope.Err == nil || len(scope.Devices) > 0 || scope.CanMint || scope.VerifiedRoster) {
				t.Fatalf("Snapshot offered conflicted org scope org-shared for wrapping: %+v", scope)
			}
		}
		if _, err := source.organization(t.Context(), "org-shared", "owner", ownerRoster); err == nil {
			t.Fatal("organization() succeeded on conflicting org device entry, want error")
		}
		remote := newAtomicMemoryWrapRemote()
		mgr := contentkeys.New(contentkeys.Config{Roster: source, Remote: remote})
		if err := mgr.Sync(t.Context()); err == nil {
			t.Fatal("Sync reported no error for the conflicted org scope")
		}
		if got := remote.wraps[contentkeys.Scope{Kind: contentkey.ScopeOrganization, ID: "org-shared"}]; len(got) > 0 {
			t.Fatalf("Sync published poisoned wraps for conflicted org: %+v", got)
		}
	}

	ownerGen, err := core.Sign(core.Entry{
		UserScope: "owner", Kind: core.KindGenesis, DeviceID: ownerDevID, DeviceKind: core.DeviceKindDaemon,
		SigningPub: ownerPub, SealingPub: ownerSeal.PublicKey().Bytes(), Signer: ownerDevID, CreatedAt: 1,
	}, ownerSign)
	if err != nil {
		t.Fatal(err)
	}
	ownerGenHash := core.EntryHash(ownerGen.Entry)
	ownerAddGW, err := core.Sign(core.Entry{
		UserScope: "owner", Seq: 1, PrevHash: ownerGenHash[:], Kind: core.KindAdd, DeviceID: gwDevID, DeviceKind: core.DeviceKindHostedService,
		SigningPub: gwPub, SealingPub: gwSeal.PublicKey().Bytes(), Signer: ownerDevID, CreatedAt: 2,
	}, ownerSign)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("hijack-non-hosted-daemon-sealing-key", func(t *testing.T) {
		runCase(t, []core.Record{ownerGen}, core.Entry{
			DeviceID:   ownerDevID,
			DeviceKind: core.DeviceKindDaemon,
			SigningPub: ownerPub,
			SealingPub: hijackSeal.PublicKey().Bytes(),
		})
	})

	t.Run("hijack-shared-hosted-service-sealing-key", func(t *testing.T) {
		runCase(t, []core.Record{ownerGen, ownerAddGW}, core.Entry{
			DeviceID:   gwDevID,
			DeviceKind: core.DeviceKindHostedService,
			SigningPub: gwPub,
			SealingPub: hijackSeal.PublicKey().Bytes(),
		})
	})

	t.Run("hijack-non-hosted-device-as-hosted-service", func(t *testing.T) {
		runCase(t, []core.Record{ownerGen}, core.Entry{
			DeviceID:   ownerDevID,
			DeviceKind: core.DeviceKindHostedService,
			SigningPub: ownerPub,
			SealingPub: ownerSeal.PublicKey().Bytes(),
		})
	})
}

func TestContentKeyRosterKeepsRevokedHostedServiceWithMismatchedSealingKey(t *testing.T) {
	t.Parallel()
	ownerSign := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x91}, ed25519.SeedSize))
	ownerPub := ownerSign.Public().(ed25519.PublicKey)
	ownerDevID, err := core.DeviceID(ownerPub)
	if err != nil {
		t.Fatal(err)
	}
	ownerSeal, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{0x92}, 32))
	if err != nil {
		t.Fatal(err)
	}

	teammateSign := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x93}, ed25519.SeedSize))
	teammatePub := teammateSign.Public().(ed25519.PublicKey)
	teammateDevID, err := core.DeviceID(teammatePub)
	if err != nil {
		t.Fatal(err)
	}
	teammateSeal, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{0x94}, 32))
	if err != nil {
		t.Fatal(err)
	}

	gwSign := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x95}, ed25519.SeedSize))
	gwPub := gwSign.Public().(ed25519.PublicKey)
	gwDevID, err := core.DeviceID(gwPub)
	if err != nil {
		t.Fatal(err)
	}
	genuineSeal, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{0x96}, 32))
	if err != nil {
		t.Fatal(err)
	}
	rogueSeal, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{0x97}, 32))
	if err != nil {
		t.Fatal(err)
	}

	ownerGen, err := core.Sign(core.Entry{
		UserScope: "owner", Kind: core.KindGenesis, DeviceID: ownerDevID, DeviceKind: core.DeviceKindDaemon,
		SigningPub: ownerPub, SealingPub: ownerSeal.PublicKey().Bytes(), Signer: ownerDevID, CreatedAt: 1,
	}, ownerSign)
	if err != nil {
		t.Fatal(err)
	}
	teamGen, err := core.Sign(core.Entry{
		UserScope: "teammate", Kind: core.KindGenesis, DeviceID: teammateDevID, DeviceKind: core.DeviceKindDaemon,
		SigningPub: teammatePub, SealingPub: teammateSeal.PublicKey().Bytes(), Signer: teammateDevID, CreatedAt: 1,
	}, teammateSign)
	if err != nil {
		t.Fatal(err)
	}
	teamGenHash := core.EntryHash(teamGen.Entry)
	teamAddRogue, err := core.Sign(core.Entry{
		UserScope: "teammate", Seq: 1, PrevHash: teamGenHash[:], Kind: core.KindAdd, DeviceID: gwDevID, DeviceKind: core.DeviceKindHostedService,
		SigningPub: gwPub, SealingPub: rogueSeal.PublicKey().Bytes(), Signer: teammateDevID, CreatedAt: 2,
	}, teammateSign)
	if err != nil {
		t.Fatal(err)
	}

	ownerRoster, ownerWire := memberWireRoster(t, "owner", []core.Record{ownerGen})
	teamRoster, teamWire := memberWireRoster(t, "teammate", []core.Record{teamGen, teamAddRogue})
	ownerRoot := ownerRoster.GenesisHash()
	teamRoot := teamRoster.GenesisHash()

	foundOrg, err := orgroster.Sign(orgroster.Entry{
		OrganizationID: "org-shared", Kind: orgroster.KindFound,
		Subject:   orgroster.Subject{UserID: "owner", Role: orgroster.RoleAdmin, RosterRoot: ownerRoot[:]},
		CreatedAt: 1, SignerUserID: "owner", SignerDeviceID: ownerDevID,
	}, ownerSign)
	if err != nil {
		t.Fatal(err)
	}
	foundHash := orgroster.EntryHash(foundOrg.Entry)
	addTeam, err := orgroster.Sign(orgroster.Entry{
		OrganizationID: "org-shared", Seq: 1, PrevHash: foundHash[:], Kind: orgroster.KindAddMember,
		Subject:   orgroster.Subject{UserID: "teammate", Role: orgroster.RoleMember, RosterRoot: teamRoot[:]},
		CreatedAt: 2, SignerUserID: "owner", SignerDeviceID: ownerDevID,
	}, ownerSign)
	if err != nil {
		t.Fatal(err)
	}

	rpc := &sharedGatewayOrgRPC{
		orgRecords: []orgroster.Record{foundOrg, addTeam},
		members:    []*pb.OrganizationMemberRoster{ownerWire, teamWire},
	}
	ownerState := &staticOwnerRoster{
		roster: ownerRoster,
		scope:  deviceroster.Scope{UserID: "owner", AccountScope: "owner"},
	}
	source := &ContentKeyRoster{
		Roster:     ownerState,
		Client:     rpc,
		Token:      func() string { return "token" },
		UserToken:  func() string { return "user-token" },
		SigningKey: ownerSign,
		SealingKey: ownerSeal,
	}
	remote := newAtomicMemoryWrapRemote()
	mgr := contentkeys.New(contentkeys.Config{Roster: source, Remote: remote})
	if err := mgr.Sync(t.Context()); err != nil {
		t.Fatalf("Sync initial v1 mint: %v", err)
	}
	orgKeyScope := contentkeys.Scope{Kind: contentkey.ScopeOrganization, ID: "org-shared"}
	if _, ref, ok := mgr.SealingKey(orgKeyScope); !ok || ref.Version != 1 {
		t.Fatalf("SealingKey after initial v1 mint = (ref=%+v, ok=%t), want v1 ready", ref, ok)
	}

	// Teammate revokes the rogue hosted-service entry (rogueSeal), while owner approves
	// the genuine hosted-service entry sharing gwDevID/gwPub with genuineSeal.
	teamAddHash := core.EntryHash(teamAddRogue.Entry)
	teamRevokeRogue, err := core.Sign(core.Entry{
		UserScope: "teammate", Seq: 2, PrevHash: teamAddHash[:], Kind: core.KindRevoke,
		DeviceID: gwDevID, Signer: teammateDevID, CreatedAt: 3,
	}, teammateSign)
	if err != nil {
		t.Fatal(err)
	}
	ownerGenHash := core.EntryHash(ownerGen.Entry)
	ownerAddGenuine, err := core.Sign(core.Entry{
		UserScope: "owner", Seq: 1, PrevHash: ownerGenHash[:], Kind: core.KindAdd, DeviceID: gwDevID, DeviceKind: core.DeviceKindHostedService,
		SigningPub: gwPub, SealingPub: genuineSeal.PublicKey().Bytes(), Signer: ownerDevID, CreatedAt: 3,
	}, ownerSign)
	if err != nil {
		t.Fatal(err)
	}
	ownerRoster, ownerWire = memberWireRoster(t, "owner", []core.Record{ownerGen, ownerAddGenuine})
	_, teamWire = memberWireRoster(t, "teammate", []core.Record{teamGen, teamAddRogue, teamRevokeRogue})
	ownerState.roster = ownerRoster
	rpc.members = []*pb.OrganizationMemberRoster{ownerWire, teamWire}

	snap, err := source.Snapshot(t.Context())
	if err != nil {
		t.Fatalf("Snapshot after sealing-key mismatch revocation: %v", err)
	}
	if len(snap.Scopes) != 2 || !slices.Contains(snap.Scopes[1].Revoked, gwDevID) {
		t.Fatalf("orgScope.Revoked = %v, want %s retained on sealing-key mismatch", snap.Scopes[1].Revoked, gwDevID)
	}
	if err := mgr.Sync(t.Context()); err != nil {
		t.Fatalf("Sync after sealing-key mismatch revocation: %v", err)
	}
	if _, _, ok := mgr.SealingKey(orgKeyScope); ok {
		t.Fatal("SealingKey remained ready for compromised v1 despite revoked hosted-service sealing-key mismatch")
	}
}
