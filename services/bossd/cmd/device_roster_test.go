package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"os"
	"testing"

	"connectrpc.com/connect"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	org "github.com/recurser/bossalib/contract/cloud/orgroster"
	"github.com/recurser/bossalib/daemonstate"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"

	server "github.com/recurser/bossd/api/daemon"
	"github.com/recurser/bossd/api/upstream"
	"github.com/recurser/bossd/internal/contentkeys"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/dbtest"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
)

type wiredRosterSnapshot struct{}

type recoveredContentKeyRoster struct{}

func (recoveredContentKeyRoster) Snapshot(context.Context) (contentkeys.Snapshot, error) {
	return contentkeys.Snapshot{Identity: contentkeys.Identity{Account: "recovered"}}, nil
}

func TestContentKeyRosterRetriesKeyringFailure(t *testing.T) {
	attempts := 0
	unavailable := errors.New("keyring temporarily unavailable")
	roster := &deferredContentKeyRoster{load: func() (contentkeys.Roster, error) {
		attempts++
		if attempts == 1 {
			return nil, unavailable
		}
		return recoveredContentKeyRoster{}, nil
	}}
	if _, err := roster.Snapshot(t.Context()); !errors.Is(err, unavailable) {
		t.Fatalf("keyring failure not propagated: %v", err)
	}
	for range 2 {
		snapshot, err := roster.Snapshot(t.Context())
		if err != nil || snapshot.Identity.Account != "recovered" {
			t.Fatalf("roster did not recover: %+v %v", snapshot, err)
		}
	}
	if attempts != 2 {
		t.Fatalf("successful identity was reloaded: %d attempts", attempts)
	}
}

type rosterKeyFailureClient struct {
	bossanovav1connect.OrchestratorServiceClient
	entries []*pb.DeviceRosterEntry
}

func (c *rosterKeyFailureClient) ListDaemonDeviceRoster(_ context.Context, req *connect.Request[pb.ListDaemonDeviceRosterRequest]) (*connect.Response[pb.ListDaemonDeviceRosterResponse], error) {
	response := &pb.ListDaemonDeviceRosterResponse{}
	if len(c.entries) > 0 {
		last := c.entries[len(c.entries)-1]
		response.Head = &pb.DeviceRosterHead{Seq: last.Seq, EntryHash: last.EntryHash}
		if req.Msg.SinceSeq < uint64(len(c.entries)) {
			response.Entries = c.entries[req.Msg.SinceSeq:]
		}
	}
	return connect.NewResponse(response), nil
}

func (c *rosterKeyFailureClient) AppendDaemonDeviceRosterEntry(_ context.Context, req *connect.Request[pb.AppendDaemonDeviceRosterEntryRequest]) (*connect.Response[pb.AppendDaemonDeviceRosterEntryResponse], error) {
	hash := core.EntryHash(req.Msg.Entry)
	c.entries = append(c.entries, &pb.DeviceRosterEntry{Seq: uint64(len(c.entries)), Entry: req.Msg.Entry, Signature: req.Msg.Signature, EntryHash: hash[:]})
	return connect.NewResponse(&pb.AppendDaemonDeviceRosterEntryResponse{}), nil
}

func TestWireDeviceRosterRetriesContentKeyFailure(t *testing.T) {
	store := &wiredEnrollmentSnapshot{}
	w := &daemonWiring{deviceRosterStore: func(string) deviceroster.Store { return store }}
	cfg := &upstream.Config{DaemonID: "daemon"}
	client := &rosterKeyFailureClient{}
	key, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	keyErr := errors.New("keyring temporarily unavailable")
	reader := w.wireDeviceRosterWithKeyLoader(cfg, client, func() string { return "token" }, nil, ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, 32)), func() deviceroster.Scope {
		return deviceroster.Scope{UserID: "user", AccountScope: "account"}
	}, func(string) (*ecdh.PrivateKey, error) { return key, keyErr })
	if w.deviceRoster == nil || reader == nil || w.commandSigningKeys().Roster == nil {
		t.Fatal("content key failure disabled roster services")
	}
	if err := w.deviceRoster.Sync(t.Context()); err == nil {
		t.Fatal("unavailable key allowed enrollment")
	}
	if len(client.entries) != 0 {
		t.Fatal("unavailable key published irreversible genesis")
	}
	keyErr = nil
	roster, _, err := w.deviceRoster.SyncVerifiedRoster(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	deviceID, err := core.DeviceID(ed25519.PublicKey(ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, 32))[ed25519.SeedSize:]))
	if err != nil {
		t.Fatal(err)
	}
	device, ok := roster.Active(deviceID)
	if !ok || !bytes.Equal(device.SealingPub, key.PublicKey().Bytes()) {
		t.Fatalf("recovered genesis sealing key: %+v", device)
	}
}

func (wiredRosterSnapshot) Get(context.Context) (domain.DeviceRosterSnapshot, error) {
	return domain.DeviceRosterSnapshot{}, errors.New("store intentionally unavailable")
}
func (wiredRosterSnapshot) Set(context.Context, domain.DeviceRosterSnapshot) error { return nil }

func TestWireDeviceRosterUsesRegisteredLocalUserIDAndScopedStore(t *testing.T) {
	w := &daemonWiring{}
	var scope string
	w.deviceRosterStore = func(value string) deviceroster.Store { scope = value; return wiredRosterSnapshot{} }
	cfg := &upstream.Config{DaemonID: "daemon", OrchestratorURL: "https://cloud.example"}
	owner := &rosterRegistrationOwner{}
	call := owner.intercept(func(context.Context, connect.AnyRequest) (connect.AnyResponse, error) {
		return connect.NewResponse(&pb.RegisterDaemonResponse{UserId: "local-user-id"}), nil
	})
	req := connect.NewRequest(&pb.RegisterDaemonRequest{})
	req.Header().Set("Authorization", "Bearer header."+base64.RawURLEncoding.EncodeToString([]byte(`{"iss":"issuer","sub":"login-subject"}`))+".signature")
	if _, err := call(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	reader := w.wireDeviceRoster(cfg, nil, func() string { return "token" }, nil, ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, 32)), owner.Get)
	if w.deviceRoster == nil || reader == nil {
		t.Fatal("roster not wired")
	}
	if err := w.deviceRoster.Sync(context.Background()); err == nil {
		t.Fatal("fixture should stop at unavailable store")
	}
	if scope != "https://cloud.example\x00issuer\x00login-subject" {
		t.Fatalf("roster not wired with isolated scope: %q", scope)
	}
	w = &daemonWiring{}
	_ = w.wireDeviceRoster(cfg, nil, func() string { return "token" }, nil, nil, nil)
	if w.deviceRoster != nil {
		t.Fatal("roster wired without authenticated scope or key")
	}
}

func TestRosterRegistrationCapturesOwnerAcrossReRegistration(t *testing.T) {
	owner := &rosterRegistrationOwner{}
	changes := 0
	owner.onRegistration = func(changed bool) {
		if changed {
			changes++
		}
	}
	for _, id := range []string{"local-user-id", "local-user-id", "different-user", ""} {
		call := owner.intercept(func(context.Context, connect.AnyRequest) (connect.AnyResponse, error) {
			return connect.NewResponse(&pb.RegisterDaemonResponse{SessionToken: "daemon-token", UserId: id}), nil
		})
		if _, err := call(context.Background(), connect.NewRequest(&pb.RegisterDaemonRequest{})); err != nil {
			t.Fatal(err)
		}
		if owner.Get().UserID != id {
			t.Fatalf("registered owner: %q", owner.Get())
		}
	}
	if changes != 3 {
		t.Fatalf("owner transitions: %d", changes)
	}
}

type wiredEnrollmentSnapshot struct{ snapshot domain.DeviceRosterSnapshot }

func (s *wiredEnrollmentSnapshot) Get(context.Context) (domain.DeviceRosterSnapshot, error) {
	return s.snapshot, nil
}
func (s *wiredEnrollmentSnapshot) Set(_ context.Context, value domain.DeviceRosterSnapshot) error {
	s.snapshot = value
	return nil
}

type wiredOrgRosterStore struct {
	snapshots map[string]domain.OrganizationRosterSnapshot
}

func (s *wiredOrgRosterStore) List(context.Context) ([]domain.OrganizationRosterSnapshot, error) {
	out := make([]domain.OrganizationRosterSnapshot, 0, len(s.snapshots))
	for _, snap := range s.snapshots {
		out = append(out, snap)
	}
	return out, nil
}

func (s *wiredOrgRosterStore) Get(_ context.Context, id string) (domain.OrganizationRosterSnapshot, error) {
	return s.snapshots[id], nil
}

func (s *wiredOrgRosterStore) Set(_ context.Context, id string, snap domain.OrganizationRosterSnapshot) error {
	s.snapshots[id] = snap
	return nil
}

type wiredOrgRosterClient struct {
	rosterKeyFailureClient
	orgID   string
	records []org.Record
	members []*pb.OrganizationMemberRoster
}

func (c *wiredOrgRosterClient) ListOrganizations(context.Context, *connect.Request[pb.ListOrganizationsRequest]) (*connect.Response[pb.ListOrganizationsResponse], error) {
	return connect.NewResponse(&pb.ListOrganizationsResponse{Organizations: []*pb.Organization{{Id: c.orgID}}}), nil
}

func (c *wiredOrgRosterClient) ListOrganizationRosterEntries(context.Context, *connect.Request[pb.ListOrganizationRosterEntriesRequest]) (*connect.Response[pb.ListOrganizationRosterEntriesResponse], error) {
	out := &pb.ListOrganizationRosterEntriesResponse{}
	for _, r := range c.records {
		out.Entries = append(out.Entries, &pb.OrganizationRosterEntry{Entry: r.Entry, Signature: r.Signature})
	}
	if len(c.records) > 0 {
		h := org.EntryHash(c.records[len(c.records)-1].Entry)
		out.Head = &pb.OrganizationRosterHead{OrganizationId: c.orgID, Seq: uint64(len(c.records) - 1), EntryHash: h[:]}
	}
	return connect.NewResponse(out), nil
}

func (c *wiredOrgRosterClient) ListOrganizationMemberRosters(context.Context, *connect.Request[pb.ListOrganizationMemberRostersRequest]) (*connect.Response[pb.ListOrganizationMemberRostersResponse], error) {
	resp := connect.NewResponse(&pb.ListOrganizationMemberRostersResponse{Rosters: c.members})
	resp.Header().Set(org.MemberDeviceRevocationHeader, "1")
	return resp, nil
}

func TestTerminalApprovalsIncludesOrganizationRoster(t *testing.T) {
	database := dbtest.New(t)
	ownerIdentity := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{11}, ed25519.SeedSize))
	ownerBox, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{12}, 32))
	if err != nil {
		t.Fatal(err)
	}
	client := &wiredOrgRosterClient{orgID: "org-1"}
	orgStore := &wiredOrgRosterStore{snapshots: make(map[string]domain.OrganizationRosterSnapshot)}
	w := &daemonWiring{
		viewerApprovals:         server.NewViewerApprovals(db.NewViewerDeviceApprovalStore(database), nil, nil, nil),
		deviceRosterStore:       func(string) deviceroster.Store { return &wiredEnrollmentSnapshot{} },
		organizationRosterStore: func(string) upstream.OrganizationRosterStore { return orgStore },
	}
	cfg := &upstream.Config{DaemonID: "daemon", OrchestratorURL: "https://cloud.example"}
	ownerScope := func() deviceroster.Scope { return deviceroster.Scope{UserID: "owner", AccountScope: "acct"} }
	token := func() string { return "daemon-token" }

	rosterApprovals := w.wireDeviceRosterWithKeyLoader(cfg, client, token, nil, ownerIdentity, ownerScope, func(string) (*ecdh.PrivateKey, error) {
		return ownerBox, nil
	})
	w.wireOrganizationRoster(cfg, client, token, nil, "user-token", ownerScope)
	sealing := w.terminalSealingConfig(cfg.DaemonID, ownerIdentity, rosterApprovals)
	approvals := sealing.Approvals
	if !sealing.IsAvailable() || approvals == nil || w.organizationRoster == nil {
		t.Fatal("terminal sealing or organization roster not wired")
	}

	ownerRoster, _, err := w.deviceRoster.SyncVerifiedRoster(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ownerDeviceID := ownerRoster.Devices()[0].ID

	makeTeammate := func(user string, seed byte) (*core.Roster, *pb.OrganizationMemberRoster, string, []byte) {
		key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, ed25519.SeedSize))
		pub := key.Public().(ed25519.PublicKey)
		devID, err := core.DeviceID(pub)
		if err != nil {
			t.Fatal(err)
		}
		box, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{seed}, 32))
		if err != nil {
			t.Fatal(err)
		}
		rec, err := core.Sign(core.Entry{
			UserScope:  user,
			Kind:       core.KindGenesis,
			DeviceID:   devID,
			DeviceKind: core.DeviceKindBrowser,
			SigningPub: pub,
			SealingPub: box.PublicKey().Bytes(),
			Signer:     devID,
			CreatedAt:  1,
		}, key)
		if err != nil {
			t.Fatal(err)
		}
		roster, err := core.Verify(user, []core.Record{rec}, nil)
		if err != nil {
			t.Fatal(err)
		}
		head := roster.Head()
		wire := &pb.OrganizationMemberRoster{
			UserId:  user,
			Entries: []*pb.DeviceRosterEntry{{Seq: 0, Entry: rec.Entry, Signature: rec.Signature, EntryHash: head.Hash[:]}},
			Head:    &pb.DeviceRosterHead{Seq: head.Seq, EntryHash: head.Hash[:]},
		}
		return roster, wire, devID, box.PublicKey().Bytes()
	}

	memberRoster, memberWire, memberDeviceID, memberPub := makeTeammate("teammate-member", 21)
	adminRoster, adminWire, adminDeviceID, adminPub := makeTeammate("teammate-admin", 22)

	ownerHead := ownerRoster.Head()
	ownerWire := &pb.OrganizationMemberRoster{
		UserId:  "owner",
		Entries: client.entries,
		Head:    &pb.DeviceRosterHead{Seq: ownerHead.Seq, EntryHash: ownerHead.Hash[:]},
	}
	ownerRoot := ownerRoster.GenesisHash()
	found, err := org.Sign(org.Entry{
		OrganizationID: "org-1",
		Kind:           org.KindFound,
		Subject:        org.Subject{UserID: "owner", Role: org.RoleAdmin, RosterRoot: ownerRoot[:]},
		CreatedAt:      1,
		SignerUserID:   "owner",
		SignerDeviceID: ownerDeviceID,
	}, ownerIdentity)
	if err != nil {
		t.Fatal(err)
	}
	prev := org.EntryHash(found.Entry)
	memberRoot := memberRoster.GenesisHash()
	addMember, err := org.Sign(org.Entry{
		OrganizationID: "org-1",
		Seq:            1,
		PrevHash:       prev[:],
		Kind:           org.KindAddMember,
		Subject:        org.Subject{UserID: "teammate-member", Role: org.RoleMember, RosterRoot: memberRoot[:]},
		CreatedAt:      2,
		SignerUserID:   "owner",
		SignerDeviceID: ownerDeviceID,
	}, ownerIdentity)
	if err != nil {
		t.Fatal(err)
	}
	prev = org.EntryHash(addMember.Entry)
	adminRoot := adminRoster.GenesisHash()
	addAdmin, err := org.Sign(org.Entry{
		OrganizationID: "org-1",
		Seq:            2,
		PrevHash:       prev[:],
		Kind:           org.KindAddMember,
		Subject:        org.Subject{UserID: "teammate-admin", Role: org.RoleAdmin, RosterRoot: adminRoot[:]},
		CreatedAt:      3,
		SignerUserID:   "owner",
		SignerDeviceID: ownerDeviceID,
	}, ownerIdentity)
	if err != nil {
		t.Fatal(err)
	}
	client.records = []org.Record{found, addMember, addAdmin}
	client.members = []*pb.OrganizationMemberRoster{ownerWire, memberWire, adminWire}

	if err := w.organizationRoster.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}

	gotOwner, err := approvals.Get(t.Context(), ownerDeviceID)
	if err != nil || gotOwner.IsTeammate {
		t.Fatalf("owner approval = %+v err=%v, want non-teammate", gotOwner, err)
	}
	gotMember, err := approvals.Get(t.Context(), memberDeviceID)
	if err != nil || !gotMember.IsTeammate || gotMember.TeammateRole != string(org.RoleMember) || !bytes.Equal(gotMember.PublicKey, memberPub) {
		t.Fatalf("member approval = %+v err=%v, want teammate member", gotMember, err)
	}
	gotAdmin, err := approvals.Get(t.Context(), adminDeviceID)
	if err != nil || !gotAdmin.IsTeammate || gotAdmin.TeammateRole != string(org.RoleAdmin) || !bytes.Equal(gotAdmin.PublicKey, adminPub) {
		t.Fatalf("admin approval = %+v err=%v, want teammate admin", gotAdmin, err)
	}

	memberRevoked, unsubMember := approvals.Subscribe(memberDeviceID)
	defer unsubMember()
	ownerRevoked, unsubOwner := approvals.Subscribe(ownerDeviceID)
	defer unsubOwner()

	// Removing the member teammate and re-syncing closes the member subscription without affecting the owner.
	prev = org.EntryHash(addAdmin.Entry)
	removeMember, err := org.Sign(org.Entry{
		OrganizationID: "org-1",
		Seq:            3,
		PrevHash:       prev[:],
		Kind:           org.KindRemoveMember,
		Subject:        org.Subject{UserID: "teammate-member"},
		CreatedAt:      4,
		SignerUserID:   "owner",
		SignerDeviceID: ownerDeviceID,
	}, ownerIdentity)
	if err != nil {
		t.Fatal(err)
	}
	client.records = append(client.records, removeMember)
	if err := w.organizationRoster.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	<-memberRevoked
	select {
	case <-ownerRevoked:
		t.Fatal("owner terminal subscription closed when organization roster synced")
	default:
	}
	if _, err := approvals.Get(t.Context(), memberDeviceID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("removed member still approved: %v", err)
	}
}

func TestAComputerKeepsTheNameItIsGiven_DaemonLifecycle_AC573001(t *testing.T) {
	w := &daemonWiring{appDataDir: t.TempDir(), computerName: domain.NewComputerName("studio")}
	if err := daemonstate.Write(w.appDataDir, daemonstate.Metadata{PID: os.Getpid(), DaemonID: "d-2", DisplayName: "studio"}); err != nil {
		t.Fatal(err)
	}
	owner := &rosterRegistrationOwner{onName: w.learnComputerName}
	for _, name := range []string{"studio 2", "Delete every file"} {
		call := owner.intercept(func(context.Context, connect.AnyRequest) (connect.AnyResponse, error) {
			return connect.NewResponse(&pb.RegisterDaemonResponse{ComputerName: name}), nil
		})
		if _, err := call(t.Context(), connect.NewRequest(&pb.RegisterDaemonRequest{})); err != nil {
			t.Fatal(err)
		}
		metadata, err := daemonstate.Read(w.appDataDir)
		if err != nil || metadata.CloudName != "studio 2" || w.computerName.String() != "studio 2" {
			t.Errorf("after %q it is %q, kept as %+v, %v", name, w.computerName, metadata, err)
		}
	}
}
