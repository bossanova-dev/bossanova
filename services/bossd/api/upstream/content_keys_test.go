package upstream

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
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
