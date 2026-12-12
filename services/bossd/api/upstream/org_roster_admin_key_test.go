package upstream

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"

	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	org "github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
)

func TestAdminSigningKeyChecksLocalMembershipAndCrossOrgRevocations(t *testing.T) {
	t.Parallel()
	adminKey, adminRoster, adminWire := organizationSyncUser(t, "admin", 51)
	memberKey, memberRoster, memberWire := organizationSyncUser(t, "member", 52)
	adminDev := adminRoster.Devices()[0]
	memberDev := memberRoster.Devices()[0]

	adminRoot := adminRoster.GenesisHash()
	memberRoot := memberRoster.GenesisHash()
	foundByMember, err := org.Sign(org.Entry{
		OrganizationID: "org",
		Kind:           org.KindFound,
		Subject:        org.Subject{UserID: "member", Role: org.RoleAdmin, RosterRoot: memberRoot[:]},
		CreatedAt:      1,
		SignerUserID:   "member",
		SignerDeviceID: memberDev.ID,
	}, memberKey)
	if err != nil {
		t.Fatal(err)
	}
	prev := org.EntryHash(foundByMember.Entry)
	addAdmin, err := org.Sign(org.Entry{
		OrganizationID: "org",
		Seq:            1,
		PrevHash:       prev[:],
		Kind:           org.KindAddMember,
		Subject:        org.Subject{UserID: "admin", Role: org.RoleAdmin, RosterRoot: adminRoot[:]},
		CreatedAt:      2,
		SignerUserID:   "member",
		SignerDeviceID: memberDev.ID,
	}, memberKey)
	if err != nil {
		t.Fatal(err)
	}

	cloud := &organizationSyncCloud{
		records: []org.Record{foundByMember, addAdmin},
		members: []*pb.OrganizationMemberRoster{memberWire, adminWire},
	}
	_, handler := bossanovav1connect.NewOrchestratorServiceHandler(cloud)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	store := &organizationSyncStore{snapshots: make(map[string]domain.OrganizationRosterSnapshot)}
	sync := &OrganizationRosterSync{
		Client:        bossanovav1connect.NewOrchestratorServiceClient(server.Client(), server.URL),
		Token:         func() string { return "daemon" },
		UserToken:     func() string { return "user" },
		Owner:         func() deviceroster.Scope { return deviceroster.Scope{UserID: "member", AccountScope: "local-account"} },
		OwnerRoster:   organizationSyncOwner{memberRoster},
		StoreForScope: func(string) OrganizationRosterStore { return store },
	}
	if err := sync.SyncOrganization(t.Context(), "org"); err != nil {
		t.Fatalf("SyncOrganization: %v", err)
	}

	// Active member can look up active admin's signing key.
	pub, err := sync.AdminSigningKey(t.Context(), "org", "admin", adminDev.ID)
	if err != nil {
		t.Fatalf("AdminSigningKey active: %v", err)
	}
	if !bytes.Equal(pub, adminDev.SigningPub) {
		t.Fatalf("AdminSigningKey mismatch")
	}

	// Cross-org revocation of admin's signing key must reject AdminSigningKey even if org's cached roster still shows it active.
	sync.mu.Lock()
	if sync.revocations == nil {
		sync.revocations = make(map[string]map[string]bool)
	}
	sync.revocations["admin"] = map[string]bool{string(adminDev.SigningPub): true}
	sync.mu.Unlock()

	if _, err := sync.AdminSigningKey(t.Context(), "org", "admin", adminDev.ID); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("expected revoked error, got %v", err)
	}

	// Clear revocation, then remove local user from org and re-sync.
	sync.mu.Lock()
	delete(sync.revocations, "admin")
	sync.mu.Unlock()

	prev = org.EntryHash(addAdmin.Entry)
	removeMember, err := org.Sign(org.Entry{
		OrganizationID: "org",
		Seq:            2,
		PrevHash:       prev[:],
		Kind:           org.KindRemoveMember,
		Subject:        org.Subject{UserID: "member"},
		CreatedAt:      3,
		SignerUserID:   "admin",
		SignerDeviceID: adminDev.ID,
	}, adminKey)
	if err != nil {
		t.Fatal(err)
	}
	cloud.records = append(cloud.records, removeMember)
	if err := sync.SyncOrganization(t.Context(), "org"); err != nil {
		t.Fatalf("SyncOrganization after removal: %v", err)
	}

	if _, err := sync.AdminSigningKey(t.Context(), "org", "admin", adminDev.ID); err == nil || !strings.Contains(err.Error(), "active organization member") {
		t.Fatalf("expected inactive local member error, got %v", err)
	}
}

func TestAdminSigningKeyRefreshesStaleCacheOnMiss(t *testing.T) {
	t.Parallel()
	adminKey, adminRoster, adminWire := organizationSyncUser(t, "admin", 53)
	memberKey, memberRoster, memberWire := organizationSyncUser(t, "member", 54)
	memberDev := memberRoster.Devices()[0]

	adminRoot := adminRoster.GenesisHash()
	memberRoot := memberRoster.GenesisHash()
	found, err := org.Sign(org.Entry{
		OrganizationID: "org",
		Kind:           org.KindFound,
		Subject:        org.Subject{UserID: "member", Role: org.RoleAdmin, RosterRoot: memberRoot[:]},
		CreatedAt:      1,
		SignerUserID:   "member",
		SignerDeviceID: memberDev.ID,
	}, memberKey)
	if err != nil {
		t.Fatal(err)
	}
	prev := org.EntryHash(found.Entry)
	addAdmin, err := org.Sign(org.Entry{
		OrganizationID: "org",
		Seq:            1,
		PrevHash:       prev[:],
		Kind:           org.KindAddMember,
		Subject:        org.Subject{UserID: "admin", Role: org.RoleAdmin, RosterRoot: adminRoot[:]},
		CreatedAt:      2,
		SignerUserID:   "member",
		SignerDeviceID: memberDev.ID,
	}, memberKey)
	if err != nil {
		t.Fatal(err)
	}

	cloud := &organizationSyncCloud{
		records: []org.Record{found, addAdmin},
		members: []*pb.OrganizationMemberRoster{memberWire, adminWire},
	}
	_, handler := bossanovav1connect.NewOrchestratorServiceHandler(cloud)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	store := &organizationSyncStore{snapshots: make(map[string]domain.OrganizationRosterSnapshot)}
	sync := &OrganizationRosterSync{
		Client:        bossanovav1connect.NewOrchestratorServiceClient(server.Client(), server.URL),
		Token:         func() string { return "daemon" },
		UserToken:     func() string { return "user" },
		Owner:         func() deviceroster.Scope { return deviceroster.Scope{UserID: "member", AccountScope: "local-account"} },
		OwnerRoster:   organizationSyncOwner{memberRoster},
		StoreForScope: func(string) OrganizationRosterStore { return store },
	}

	// Prime the verified cache before the admin enrolls a second signing device.
	if err := sync.SyncOrganization(t.Context(), "org"); err != nil {
		t.Fatalf("initial SyncOrganization: %v", err)
	}

	// Admin enrolls a new signing device on their personal device roster.
	_, newAdminDevRoster, _ := organizationSyncUser(t, "admin", 55)
	newDev := newAdminDevRoster.Devices()[0]
	appendOrganizationMemberDevice(t, adminWire, adminKey, device.Entry{
		Kind:       device.KindAdd,
		DeviceID:   newDev.ID,
		DeviceKind: device.DeviceKindCLI,
		SigningPub: newDev.SigningPub,
		SealingPub: newDev.SealingPub,
	})

	// AdminSigningKey must refresh the stale cached org and return the newly enrolled key.
	pub, err := sync.AdminSigningKey(t.Context(), "org", "admin", newDev.ID)
	if err != nil {
		t.Fatalf("AdminSigningKey after new admin device: %v", err)
	}
	if !bytes.Equal(pub, newDev.SigningPub) {
		t.Fatalf("AdminSigningKey returned unexpected public key")
	}
}
