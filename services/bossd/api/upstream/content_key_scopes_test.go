package upstream

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossd/internal/contentkeys"
	"github.com/recurser/bossd/internal/deviceroster"
)

type scopeTestDevice struct {
	sign ed25519.PrivateKey
	id   string
	seal *ecdh.PrivateKey
}

func newScopeTestDevice(t *testing.T, seed byte) scopeTestDevice {
	t.Helper()
	sign := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, ed25519.SeedSize))
	id, err := core.DeviceID(sign.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	seal, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{seed + 1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return scopeTestDevice{sign: sign, id: id, seal: seal}
}

func (d scopeTestDevice) daemonEntry(kind core.EntryKind, withSealing bool) core.Entry {
	e := core.Entry{Kind: kind, DeviceID: d.id, DeviceKind: core.DeviceKindDaemon, SigningPub: d.sign.Public().(ed25519.PublicKey)}
	if withSealing {
		e.SealingPub = d.seal.PublicKey().Bytes()
	}
	return e
}

// ownerChain appends signed entries to the owner's device roster and serves it as verified.
type ownerChain struct {
	t       *testing.T
	records []core.Record
	owner   staticOwnerRoster
}

func newOwnerChain(t *testing.T) *ownerChain {
	return &ownerChain{t: t, owner: staticOwnerRoster{scope: deviceroster.Scope{UserID: "owner", AccountScope: "owner"}}}
}

func (c *ownerChain) append(e core.Entry, signer scopeTestDevice) {
	c.t.Helper()
	e.UserScope, e.Seq, e.Signer, e.CreatedAt = "owner", uint64(len(c.records)), signer.id, uint64(len(c.records)+1)
	if len(c.records) > 0 {
		prev := core.EntryHash(c.records[len(c.records)-1].Entry)
		e.PrevHash = prev[:]
	}
	record, err := core.Sign(e, signer.sign)
	if err != nil {
		c.t.Fatal(err)
	}
	c.records = append(c.records, record)
	verified, err := core.Verify("owner", c.records, nil)
	if err != nil {
		c.t.Fatal(err)
	}
	c.owner.roster = verified
}

func (c *ownerChain) keys(d scopeTestDevice, client bossanovav1connect.OrchestratorServiceClient, remote contentkeys.Remote) *contentkeys.Manager {
	source := &ContentKeyRoster{Roster: &c.owner, Client: client, Token: func() string { return "token" }, UserToken: func() string { return "user-token" }, SigningKey: d.sign, SealingKey: d.seal}
	return contentkeys.New(contentkeys.Config{Roster: source, Remote: remote})
}

// scopedOrgsRPC serves organizations whose roster or repository listing can fail one by one.
type scopedOrgsRPC struct {
	bossanovav1connect.OrchestratorServiceClient
	listErr   error
	orgs      []*pb.Organization
	rosterErr map[string]error
	reposErr  map[string]error
	repos     map[string]string
}

func (c *scopedOrgsRPC) ListOrganizations(context.Context, *connect.Request[pb.ListOrganizationsRequest]) (*connect.Response[pb.ListOrganizationsResponse], error) {
	if c.listErr != nil {
		return nil, c.listErr
	}
	return connect.NewResponse(&pb.ListOrganizationsResponse{Organizations: c.orgs}), nil
}

func (c *scopedOrgsRPC) ListOrganizationRosterEntries(_ context.Context, req *connect.Request[pb.ListOrganizationRosterEntriesRequest]) (*connect.Response[pb.ListOrganizationRosterEntriesResponse], error) {
	if err := c.rosterErr[req.Msg.OrganizationId]; err != nil {
		return nil, err
	}
	return connect.NewResponse(&pb.ListOrganizationRosterEntriesResponse{}), nil
}

func (c *scopedOrgsRPC) ListOrganizationMemberRosters(context.Context, *connect.Request[pb.ListOrganizationMemberRostersRequest]) (*connect.Response[pb.ListOrganizationMemberRostersResponse], error) {
	return connect.NewResponse(&pb.ListOrganizationMemberRostersResponse{}), nil
}

func (c *scopedOrgsRPC) ListRepoOrganizations(_ context.Context, req *connect.Request[pb.ListRepoOrganizationsRequest]) (*connect.Response[pb.ListRepoOrganizationsResponse], error) {
	org := req.Msg.OrganizationId
	if err := c.reposErr[org]; err != nil {
		return nil, err
	}
	out := &pb.ListRepoOrganizationsResponse{}
	if repo := c.repos[org]; repo != "" {
		out.Mappings = append(out.Mappings, &pb.RepoOrganizationMapping{OrganizationId: org, RepoOriginUrl: repo})
	}
	return connect.NewResponse(out), nil
}

func problemsByKind(m *contentkeys.Manager) map[contentkeys.ProblemKind][]string {
	out := make(map[contentkeys.ProblemKind][]string)
	for _, p := range m.Status().Problems() {
		id := ""
		if p.Scope != nil {
			id = p.Scope.ID
		}
		out[p.Kind] = append(out[p.Kind], id)
	}
	return out
}

func TestOneFailingOrganizationNeverBlocksTheUserScope_TerminalEncryption_AC301801(t *testing.T) {
	root := newScopeTestDevice(t, 0x11)
	chain := newOwnerChain(t)
	chain.append(root.daemonEntry(core.KindGenesis, true), root)
	client := &scopedOrgsRPC{
		orgs:      []*pb.Organization{{Id: "personal", IsPersonal: true}, {Id: "broken"}, {Id: "unlisted"}},
		rosterErr: map[string]error{"broken": errors.New("roster backend down")},
		reposErr:  map[string]error{"unlisted": errors.New("repository listing down")},
		repos:     map[string]string{"personal": "https://github.com/owner/mine", "broken": "https://github.com/acme/broken"},
	}
	remote := newAtomicMemoryWrapRemote()
	keys := chain.keys(root, client, remote)
	user := contentkeys.Scope{Kind: contentkey.ScopeUser, ID: "owner"}
	const unmapped = "https://github.com/acme/unmapped"

	if err := keys.Sync(t.Context()); err == nil || !strings.Contains(err.Error(), "broken") {
		t.Fatalf("Sync err = %v, want the broken organization's failure", err)
	}
	if _, _, _, ok := keys.UserSealingKey(); !ok {
		t.Fatal("user scope did not sync beside a failing organization")
	}
	problems := problemsByKind(keys)
	if got := problems[contentkeys.ProblemSyncFailed]; len(got) != 1 || got[0] != "broken" {
		t.Fatalf("sync problems %v, want only the broken organization", problems)
	}
	if got := problems[contentkeys.ProblemRouting]; len(got) != 1 || got[0] != "unlisted" {
		t.Fatalf("routing problems %v, want only the unlisted organization", problems)
	}
	for kind, scopes := range problems {
		for _, id := range scopes {
			if id == "owner" || id == "" {
				t.Fatalf("problem kind %d reported for the user scope or the whole sync: %v", kind, problems)
			}
		}
	}
	if _, _, legacy, ok := keys.OrganizationSealingKey("broken"); ok || legacy {
		t.Fatalf("unverified organization seals or allows plaintext: ok=%v legacy=%v", ok, legacy)
	}
	if s, ok := keys.SessionScope("", "https://github.com/owner/mine"); !ok || s.Scope != user {
		t.Fatalf("personal repository routed to %+v %v", s, ok)
	}
	if s, ok := keys.SessionScope("", "https://github.com/acme/broken"); !ok || s.Scope.ID != "broken" {
		t.Fatalf("broken organization's repository routed to %+v %v", s, ok)
	}
	if s, ok := keys.SessionScope("", unmapped); ok {
		t.Fatalf("repository that may belong to the unlisted organization routed to %+v", s)
	}

	client.reposErr = nil
	_ = keys.Sync(t.Context())
	if s, ok := keys.SessionScope("", unmapped); !ok || s.Scope != user {
		t.Fatalf("unmapped repository after every list loaded routed to %+v %v", s, ok)
	}

	client.listErr = errors.New("organizations down")
	_ = keys.Sync(t.Context())
	if _, _, _, ok := keys.UserSealingKey(); !ok {
		t.Fatal("user scope stopped syncing when the organization list failed")
	}
	if s, ok := keys.SessionScope("", "https://github.com/acme/broken"); !ok || s.Scope.ID != "broken" {
		t.Fatalf("last organization list not kept for routing: %+v %v", s, ok)
	}
	if got := problemsByKind(keys)[contentkeys.ProblemRouting]; len(got) != 1 || got[0] != "" {
		t.Fatalf("routing problems %v, want the organization list failure", got)
	}

	fresh := chain.keys(root, client, remote)
	if err := fresh.Sync(t.Context()); err != nil {
		t.Fatalf("daemon without an organization list failed its user scope: %v", err)
	}
	if _, _, _, ok := fresh.UserSealingKey(); !ok {
		t.Fatal("user scope did not sync without an organization list")
	}
	if s, ok := fresh.SessionScope("", "https://github.com/owner/mine"); ok {
		t.Fatalf("repository routed with no organization list: %+v", s)
	}
}

// scanBeforePublish hides every wrap until its first publish, as if the scan ran
// before a peer's mint landed.
type scanBeforePublish struct {
	*atomicMemoryWrapRemote
	published bool
	conflicts int
}

func (r *scanBeforePublish) List(ctx context.Context, scope contentkeys.Scope, device string) ([]contentkey.WrappedKey, error) {
	if !r.published {
		return nil, nil
	}
	return r.atomicMemoryWrapRemote.List(ctx, scope, device)
}

func (r *scanBeforePublish) Publish(ctx context.Context, wraps []contentkey.WrappedKey) error {
	err := r.atomicMemoryWrapRemote.Publish(ctx, wraps)
	if errors.Is(err, contentkeys.ErrAlreadyExists) {
		r.conflicts++
	}
	r.published = true
	return err
}

func TestNonGenesisDaemonMintsTheUserKeyTheRootNeverMinted_TerminalEncryption_AC301802(t *testing.T) {
	root, laptop, desktop := newScopeTestDevice(t, 0x21), newScopeTestDevice(t, 0x31), newScopeTestDevice(t, 0x41)
	chain := newOwnerChain(t)
	// The root predates sealing keys, so it never minted; it is retired before it could.
	chain.append(root.daemonEntry(core.KindGenesis, false), root)
	chain.append(laptop.daemonEntry(core.KindAdd, true), root)
	chain.append(desktop.daemonEntry(core.KindAdd, true), root)
	chain.append(core.Entry{Kind: core.KindRevoke, DeviceID: root.id}, laptop)
	client := &scopedOrgsRPC{orgs: []*pb.Organization{{Id: "personal", IsPersonal: true}}}
	remote := newAtomicMemoryWrapRemote()
	racing := &scanBeforePublish{atomicMemoryWrapRemote: remote}
	laptopKeys := chain.keys(laptop, client, remote)
	desktopKeys := chain.keys(desktop, client, racing)

	if err := laptopKeys.Sync(t.Context()); err != nil {
		t.Fatalf("laptop sync: %v", err)
	}
	// The desktop decided to mint before the laptop's key was visible; bosso keeps one.
	if err := desktopKeys.Sync(t.Context()); err != nil {
		t.Fatalf("desktop sync after losing the mint race: %v", err)
	}
	if racing.conflicts != 1 {
		t.Fatalf("desktop published %d conflicting mints, want 1", racing.conflicts)
	}
	laptopKey, laptopRef, _, ok := laptopKeys.UserSealingKey()
	if !ok || laptopRef.Version != 1 {
		t.Fatalf("laptop holds no user key: %+v %v", laptopRef, ok)
	}
	desktopKey, desktopRef, _, ok := desktopKeys.UserSealingKey()
	if !ok || desktopRef != laptopRef || !bytes.Equal(desktopKey, laptopKey) {
		t.Fatalf("desktop key %+v differs from the winning mint %+v", desktopRef, laptopRef)
	}
	for device, versions := range remote.wraps[contentkeys.Scope{Kind: contentkey.ScopeUser, ID: "owner"}] {
		for version, w := range versions {
			if version != 1 || w.SignerDeviceID != laptop.id {
				t.Fatalf("wrap for %s is version %d signed by %s, want only the laptop's v1", device, version, w.SignerDeviceID)
			}
		}
	}
}

func TestDaemonWaitsForTheExistingUserKeyInsteadOfMinting_TerminalEncryption_AC301802(t *testing.T) {
	root, laptop := newScopeTestDevice(t, 0x51), newScopeTestDevice(t, 0x61)
	chain := newOwnerChain(t)
	chain.append(root.daemonEntry(core.KindGenesis, true), root)
	client := &scopedOrgsRPC{orgs: []*pb.Organization{{Id: "personal", IsPersonal: true}}}
	remote := newAtomicMemoryWrapRemote()
	user := contentkeys.Scope{Kind: contentkey.ScopeUser, ID: "owner"}
	rootKeys := chain.keys(root, client, remote)
	if err := rootKeys.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	chain.append(laptop.daemonEntry(core.KindAdd, true), root)
	laptopKeys := chain.keys(laptop, client, remote)

	if err := laptopKeys.Sync(t.Context()); err != nil {
		t.Fatalf("laptop sync: %v", err)
	}
	if _, _, legacy, ok := laptopKeys.UserSealingKey(); ok || legacy || laptopKeys.AllowsPlaintext(user) {
		t.Fatalf("laptop without the existing key sealed or allowed plaintext: ok=%v legacy=%v", ok, legacy)
	}
	if got := problemsByKind(laptopKeys)[contentkeys.ProblemAwaitingKey]; len(got) != 1 || got[0] != "owner" {
		t.Fatalf("laptop problems %v, want it waiting for the account key", laptopKeys.Status().Problems())
	}
	for _, w := range remote.wraps[user][laptop.id] {
		if w.SignerDeviceID == laptop.id {
			t.Fatal("laptop minted a second user key while one existed")
		}
	}

	if err := rootKeys.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := laptopKeys.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	rootKey, rootRef, _, _ := rootKeys.UserSealingKey()
	laptopKey, laptopRef, _, ok := laptopKeys.UserSealingKey()
	if !ok || laptopRef != rootRef || !bytes.Equal(laptopKey, rootKey) {
		t.Fatalf("laptop key %+v %v, want the root's shared key %+v", laptopRef, ok, rootRef)
	}
}
