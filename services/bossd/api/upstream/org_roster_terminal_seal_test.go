package upstream

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net/http/httptest"
	"sync"
	"testing"

	"connectrpc.com/connect"
	org "github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/streamseal"
	"google.golang.org/protobuf/proto"
)

func TestTerminalSealingWithOrganizationRosterSync_TerminalEncryption_AC296402(t *testing.T) {
	pub, identity, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ownerKey, owner, ownerWire := organizationSyncUser(t, "owner", 81)
	_, memberRoster, memberWire := organizationSyncUser(t, "member-user", 82)
	_, adminRoster, adminWire := organizationSyncUser(t, "admin-user", 83)

	memberBox, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{82}, 32))
	if err != nil {
		t.Fatal(err)
	}
	adminBox, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{83}, 32))
	if err != nil {
		t.Fatal(err)
	}
	ownerBox, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{81}, 32))
	if err != nil {
		t.Fatal(err)
	}

	orgRecords := buildOrgRecords(t, "org-main", ownerKey, owner, "member-user", memberRoster, org.RoleMember)
	prev := org.EntryHash(orgRecords[len(orgRecords)-1].Entry)
	adminRoot := adminRoster.GenesisHash()
	addAdmin, err := org.Sign(org.Entry{
		OrganizationID: "org-main",
		Seq:            2,
		PrevHash:       prev[:],
		Kind:           org.KindAddMember,
		Subject:        org.Subject{UserID: "admin-user", Role: org.RoleAdmin, RosterRoot: adminRoot[:]},
		CreatedAt:      3,
		SignerUserID:   "owner",
		SignerDeviceID: owner.Devices()[0].ID,
	}, ownerKey)
	if err != nil {
		t.Fatal(err)
	}
	orgRecords = append(orgRecords, addAdmin)

	cloud := &multiOrgSyncCloud{
		orgIDs:  []string{"org-main"},
		records: map[string][]org.Record{"org-main": orgRecords},
		members: map[string][]*pb.OrganizationMemberRoster{"org-main": {ownerWire, memberWire, adminWire}},
	}
	_, handler := bossanovav1connect.NewOrchestratorServiceHandler(cloud)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	store := &organizationSyncStore{snapshots: make(map[string]domain.OrganizationRosterSnapshot)}
	orgSync := &OrganizationRosterSync{
		Client:        bossanovav1connect.NewOrchestratorServiceClient(server.Client(), server.URL),
		Token:         func() string { return "daemon" },
		UserToken:     func() string { return "user" },
		Owner:         func() deviceroster.Scope { return deviceroster.Scope{UserID: "owner", AccountScope: "local-account"} },
		OwnerRoster:   organizationSyncOwner{owner},
		StoreForScope: func(string) OrganizationRosterStore { return store },
	}
	if err := orgSync.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}

	ownerDeviceID := owner.Devices()[0].ID
	memberDeviceID := memberRoster.Devices()[0].ID
	adminDeviceID := adminRoster.Devices()[0].ID
	ownerApprovals := &signerTerminalApprovals{
		approvals: map[string]*domain.ViewerDeviceApproval{
			ownerDeviceID: {ViewerDeviceID: ownerDeviceID, PublicKey: ownerBox.PublicKey().Bytes()},
		},
		revoked: make(chan struct{}),
	}
	combined := deviceroster.CombineApprovals(ownerApprovals, orgSync)

	attachAndCheck := func(t *testing.T, attachID, deviceID string, boxKey *ecdh.PrivateKey, wantWritable bool) (*testHarness, chan *pb.TerminalServerMessage) {
		t.Helper()
		h := newUploadHarness(t, &stubUploadManager{})
		h.client.cloudControl = targetPolicy{machine: config.CloudControlFull, encryptionRequired: true}
		h.client.sealing = TerminalSealingConfig{DaemonID: "daemon", IdentityKey: identity, Approvals: combined}
		out := make(chan *pb.TerminalServerMessage, 16)
		h.client.handleAttach(t.Context(), &pb.TerminalAttachCommand{
			AttachId:       attachID,
			ChatId:         "claude-1",
			Cols:           120,
			Rows:           40,
			ViewerDeviceId: deviceID,
		}, out)
		t.Cleanup(h.client.closeAllAttaches)

		first := <-out
		sk := first.GetSealedKey()
		if sk == nil {
			t.Fatalf("device %q: expected sealed key, got %v", deviceID, first)
		}
		key, err := streamseal.OpenAttachKey(
			boxKey,
			pub,
			streamseal.AttachContext{DaemonID: "daemon", ViewerDeviceID: deviceID, AttachID: attachID, ChatID: "claude-1"},
			streamseal.SealedAttachKey{Box: sk.Box, Signature: sk.Signature},
		)
		if err != nil {
			t.Fatalf("device %q: OpenAttachKey: %v", deviceID, err)
		}

		cfg := h.factory.lastConfig()
		if cfg.ReadOnly != !wantWritable {
			t.Fatalf("device %q: ReadOnly = %v, want %v", deviceID, cfg.ReadOnly, !wantWritable)
		}
		a := h.factory.get(attachID)
		sealer, err := streamseal.NewFrameSealer(key, streamseal.ViewerToDaemon, attachID)
		if err != nil {
			t.Fatal(err)
		}
		counter, sealedInput, err := sealer.Seal([]byte("hi"))
		if err != nil {
			t.Fatal(err)
		}
		sess := newTerminalStreamSession()
		h.client.handleClientMessage(t.Context(), &pb.TerminalClientMessage{
			Msg: &pb.TerminalClientMessage_Input{Input: &pb.TerminalInputCommand{AttachId: attachID, Data: sealedInput, IsSealed: true, FrameCounter: counter}},
		}, out, sess)
		h.client.handleClientMessage(t.Context(), &pb.TerminalClientMessage{
			Msg: &pb.TerminalClientMessage_Resize{Resize: &pb.TerminalResizeCommand{AttachId: attachID, Cols: 160, Rows: 50}},
		}, out, sess)

		a.mu.Lock()
		inputs, resizes := a.inputs, a.resizes
		a.mu.Unlock()
		if wantWritable {
			if len(inputs) != 1 || string(inputs[0]) != "hi" || len(resizes) != 1 {
				t.Fatalf("device %q: writable inputs=%q resizes=%v", deviceID, inputs, resizes)
			}
		} else if len(inputs) != 0 || len(resizes) != 0 {
			t.Fatalf("device %q: read-only delivered inputs=%q resizes=%v", deviceID, inputs, resizes)
		}
		return h, out
	}

	memberHarness, memberOut := attachAndCheck(t, "att-member", memberDeviceID, memberBox, false)
	adminHarness, adminOut := attachAndCheck(t, "att-admin", adminDeviceID, adminBox, true)
	ownerHarness, ownerOut := attachAndCheck(t, "att-owner", ownerDeviceID, ownerBox, true)
	stillOpen := func(t *testing.T, name string, h *testHarness, attachID string, out chan *pb.TerminalServerMessage) {
		t.Helper()
		h.factory.get(attachID).output <- &pb.TerminalDataChunk{AttachId: attachID, Data: []byte("still-alive")}
		if msg := <-out; msg.GetData() == nil || !msg.GetData().GetIsSealed() {
			t.Fatalf("%s attach did not survive the org refresh: %v", name, msg)
		}
	}
	// The live stream's refresh loop owns each requested epoch until it settles.
	releaseRunner := orgSync.registerRefreshRunner()
	defer releaseRunner()
	refresh := func(t *testing.T) {
		t.Helper()
		if err := orgSync.requestRefresh(); err != nil {
			t.Fatal(err)
		}
		if err := orgSync.refreshPending(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	// A refresh that re-verifies an unchanged roster, as on any OrganizationRosterHead push, keeps every attach open.
	refresh(t)
	stillOpen(t, "member", memberHarness, "att-member", memberOut)
	stillOpen(t, "admin", adminHarness, "att-admin", adminOut)
	stillOpen(t, "owner", ownerHarness, "att-owner", ownerOut)

	// A refresh that removes the member ends only the member's attach.
	prevHash := org.EntryHash(orgRecords[len(orgRecords)-1].Entry)
	removeMember, err := org.Sign(org.Entry{
		OrganizationID: "org-main",
		Seq:            uint64(len(orgRecords)),
		PrevHash:       prevHash[:],
		Kind:           org.KindRemoveMember,
		Subject:        org.Subject{UserID: "member-user"},
		CreatedAt:      4,
		SignerUserID:   "owner",
		SignerDeviceID: owner.Devices()[0].ID,
	}, ownerKey)
	if err != nil {
		t.Fatal(err)
	}
	cloud.records["org-main"] = append(append([]org.Record(nil), orgRecords...), removeMember)
	refresh(t)
	if exit := (<-memberOut).GetExited(); exit == nil || exit.GetReason() != viewerNotApproved {
		t.Fatalf("removed member attach after refresh: %v, want exit %q", exit, viewerNotApproved)
	}
	stillOpen(t, "admin", adminHarness, "att-admin", adminOut)
	stillOpen(t, "owner", ownerHarness, "att-owner", ownerOut)

	// Publishing a second org where an active admin teammate is only a member must revoke their admin subscription.
	if err := orgSync.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	directAdminRevoked, unsubDirectAdmin := orgSync.Subscribe(adminDeviceID)
	defer unsubDirectAdmin()
	adminRevoked, unsubAdmin := combined.Subscribe(adminDeviceID)
	defer unsubAdmin()
	ownerRevoked, unsubOwner := combined.Subscribe(ownerDeviceID)
	defer unsubOwner()

	cloud.orgIDs = append(cloud.orgIDs, "org-narrow")
	cloud.records["org-narrow"] = buildOrgRecords(t, "org-narrow", ownerKey, owner, "admin-user", adminRoster, org.RoleMember)
	cloud.members["org-narrow"] = []*pb.OrganizationMemberRoster{proto.CloneOf(ownerWire), proto.CloneOf(adminWire)}
	if err := orgSync.SyncOrganization(t.Context(), "org-narrow"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-directAdminRevoked:
	default:
		t.Fatal("admin subscription was not revoked when a second org narrowed role to member")
	}
	<-adminRevoked
	select {
	case <-ownerRevoked:
		t.Fatal("owner subscription was revoked when a second org published")
	default:
	}
}

type gatedMultiOrgClient struct {
	bossanovav1connect.OrchestratorServiceClient
	mu      sync.Mutex
	onEntry func(ctx context.Context, orgID string) error
}

func (c *gatedMultiOrgClient) ListOrganizationRosterEntries(ctx context.Context, req *connect.Request[pb.ListOrganizationRosterEntriesRequest]) (*connect.Response[pb.ListOrganizationRosterEntriesResponse], error) {
	c.mu.Lock()
	hook := c.onEntry
	c.mu.Unlock()
	if hook != nil {
		if err := hook(ctx, req.Msg.GetOrganizationId()); err != nil {
			return nil, err
		}
	}
	return c.OrchestratorServiceClient.ListOrganizationRosterEntries(ctx, req)
}

func TestOrgRosterMultiOrgNarrowingFailClosed(t *testing.T) {
	ownerKey, owner, ownerWire := organizationSyncUser(t, "owner", 84)
	_, teammate, teammateWire := organizationSyncUser(t, "teammate", 85)
	teammateDeviceID := teammate.Devices()[0].ID

	cloud := &multiOrgSyncCloud{
		orgIDs: []string{"org-admin", "org-member"},
		records: map[string][]org.Record{
			"org-admin":  buildOrgRecords(t, "org-admin", ownerKey, owner, "teammate", teammate, org.RoleAdmin),
			"org-member": buildOrgRecords(t, "org-member", ownerKey, owner, "teammate", teammate, org.RoleMember),
		},
		members: map[string][]*pb.OrganizationMemberRoster{
			"org-admin":  {proto.CloneOf(ownerWire), proto.CloneOf(teammateWire)},
			"org-member": {proto.CloneOf(ownerWire), proto.CloneOf(teammateWire)},
		},
	}
	_, handler := bossanovav1connect.NewOrchestratorServiceHandler(cloud)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	store := &organizationSyncStore{snapshots: make(map[string]domain.OrganizationRosterSnapshot)}
	baseClient := bossanovav1connect.NewOrchestratorServiceClient(server.Client(), server.URL)
	gated := &gatedMultiOrgClient{OrchestratorServiceClient: baseClient}

	newSync := func(client bossanovav1connect.OrchestratorServiceClient) *OrganizationRosterSync {
		return &OrganizationRosterSync{
			Client:        client,
			Token:         func() string { return "daemon" },
			UserToken:     func() string { return "user" },
			Owner:         func() deviceroster.Scope { return deviceroster.Scope{UserID: "owner", AccountScope: "local-account"} },
			OwnerRoster:   organizationSyncOwner{owner},
			StoreForScope: func(string) OrganizationRosterStore { return store },
		}
	}

	assertRole := func(t *testing.T, s *OrganizationRosterSync, want org.Role, label string) {
		t.Helper()
		approval, err := s.Get(t.Context(), teammateDeviceID)
		if err != nil {
			t.Fatalf("%s: Get: %v", label, err)
		}
		if approval.TeammateRole != string(want) {
			t.Fatalf("%s: TeammateRole = %q, want %q", label, approval.TeammateRole, want)
		}
	}

	// 1. While org-member is in-flight during Sync and after org-member fails, org-admin alone must narrow to member.
	orgSync := newSync(gated)
	entered := make(chan struct{})
	release := make(chan struct{})
	gated.onEntry = func(_ context.Context, orgID string) error {
		if orgID == "org-member" {
			close(entered)
			<-release
			return errors.New("org-member sync failed")
		}
		return nil
	}
	syncDone := make(chan error, 1)
	go func() { syncDone <- orgSync.Sync(t.Context()) }()
	<-entered
	assertRole(t, orgSync, org.RoleMember, "during in-flight org-member sync")
	close(release)
	if err := <-syncDone; err == nil {
		t.Fatal("Sync succeeded despite org-member failure")
	}
	assertRole(t, orgSync, org.RoleMember, "after org-member sync failure")

	// Complete a clean Sync so both orgs are verified and persisted.
	gated.mu.Lock()
	gated.onEntry = nil
	gated.mu.Unlock()
	if err := orgSync.Sync(t.Context()); err != nil {
		t.Fatalf("clean Sync: %v", err)
	}
	assertRole(t, orgSync, org.RoleMember, "after full two-org sync")

	// 2. SyncOrganization(org-member) (e.g. from AdminSigningKey) invalidates org-member; both in-flight and on failure must stay member.
	entered2 := make(chan struct{})
	release2 := make(chan struct{})
	gated.mu.Lock()
	gated.onEntry = func(_ context.Context, orgID string) error {
		if orgID == "org-member" {
			close(entered2)
			<-release2
			return errors.New("org-member refresh failed")
		}
		return nil
	}
	gated.mu.Unlock()
	singleDone := make(chan error, 1)
	go func() { singleDone <- orgSync.SyncOrganization(t.Context(), "org-member") }()
	<-entered2
	assertRole(t, orgSync, org.RoleMember, "during single-org SyncOrganization(org-member)")
	close(release2)
	if err := <-singleDone; err == nil {
		t.Fatal("SyncOrganization(org-member) succeeded despite injected error")
	}
	assertRole(t, orgSync, org.RoleMember, "after failed SyncOrganization(org-member)")

	// 3. After restart, if an untrusted cloud omits org-member from ListOrganizations, the persisted snapshot still narrows to member.
	cloud.orgIDs = []string{"org-admin"}
	restarted := newSync(baseClient)
	if err := restarted.Sync(t.Context()); err != nil {
		t.Fatalf("restarted Sync with omitted org-member: %v", err)
	}
	assertRole(t, restarted, org.RoleMember, "after restart with org-member omitted by cloud")
}
