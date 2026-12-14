package upstream

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net/http/httptest"
	"testing"

	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	org "github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
	"google.golang.org/protobuf/proto"
)

// pendingRoleFixture puts an admin teammate in org-a and an unrelated member in
// org-b, listed in that order, so org-b is still pending when org-a publishes.
func pendingRoleFixture(t *testing.T) (*OrganizationRosterSync, *gatedMultiOrgClient, string) {
	t.Helper()
	w := newPendingRoleWorld(t)
	return w.sync, w.gated, w.teammateID
}

type pendingRoleWorld struct {
	sync       *OrganizationRosterSync
	gated      *gatedMultiOrgClient
	cloud      *multiOrgSyncCloud
	ownerKey   ed25519.PrivateKey
	owner      *device.Roster
	teammateID string
}

func newPendingRoleWorld(t *testing.T) pendingRoleWorld {
	t.Helper()
	ownerKey, owner, ownerWire := organizationSyncUser(t, "owner", 86)
	_, teammate, teammateWire := organizationSyncUser(t, "teammate", 87)
	_, other, otherWire := organizationSyncUser(t, "other", 88)
	cloud := &multiOrgSyncCloud{
		orgIDs: []string{"org-a", "org-b"},
		records: map[string][]org.Record{
			"org-a": buildOrgRecords(t, "org-a", ownerKey, owner, "teammate", teammate, org.RoleAdmin),
			"org-b": buildOrgRecords(t, "org-b", ownerKey, owner, "other", other, org.RoleMember),
		},
		members: map[string][]*pb.OrganizationMemberRoster{
			"org-a": {proto.CloneOf(ownerWire), proto.CloneOf(teammateWire)},
			"org-b": {proto.CloneOf(ownerWire), proto.CloneOf(otherWire)},
		},
	}
	_, handler := bossanovav1connect.NewOrchestratorServiceHandler(cloud)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	gated := &gatedMultiOrgClient{OrchestratorServiceClient: bossanovav1connect.NewOrchestratorServiceClient(server.Client(), server.URL)}
	store := &organizationSyncStore{snapshots: make(map[string]domain.OrganizationRosterSnapshot)}
	sync := &OrganizationRosterSync{
		Client:        gated,
		Token:         func() string { return "daemon" },
		UserToken:     func() string { return "user" },
		Owner:         func() deviceroster.Scope { return deviceroster.Scope{UserID: "owner", AccountScope: "local-account"} },
		OwnerRoster:   organizationSyncOwner{owner},
		StoreForScope: func(string) OrganizationRosterStore { return store },
	}
	if err := sync.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	return pendingRoleWorld{sync: sync, gated: gated, cloud: cloud, ownerKey: ownerKey, owner: owner, teammateID: teammate.Devices()[0].ID}
}

// removeOrgMember appends an owner-signed removal of user to orgID's roster.
func (w pendingRoleWorld) removeOrgMember(t *testing.T, orgID, user string) {
	t.Helper()
	records := w.cloud.records[orgID]
	prev := org.EntryHash(records[len(records)-1].Entry)
	remove, err := org.Sign(org.Entry{
		OrganizationID: orgID,
		Seq:            uint64(len(records)),
		PrevHash:       prev[:],
		Kind:           org.KindRemoveMember,
		Subject:        org.Subject{UserID: user},
		CreatedAt:      uint64(len(records) + 1),
		SignerUserID:   "owner",
		SignerDeviceID: w.owner.Devices()[0].ID,
	}, w.ownerKey)
	if err != nil {
		t.Fatal(err)
	}
	w.cloud.records[orgID] = append(records, remove)
}

func requireSubscribed(t *testing.T, revoked <-chan struct{}, label string) {
	t.Helper()
	select {
	case <-revoked:
		t.Fatalf("%s revoked an unchanged admin teammate", label)
	default:
	}
}

func TestOrgRosterRefreshKeepsAdminTeammateWhileAnotherOrgIsPending(t *testing.T) {
	sync, _, teammateID := pendingRoleFixture(t)
	revoked, unsubscribe := sync.Subscribe(teammateID)
	defer unsubscribe()

	if err := sync.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	requireSubscribed(t, revoked, "a full refresh")
	approval, err := sync.Get(t.Context(), teammateID)
	if err != nil || approval.TeammateRole != string(org.RoleAdmin) {
		t.Fatalf("teammate after refresh = %+v, %v; want admin", approval, err)
	}
}

func TestOrgRosterSingleOrgSyncKeepsUnrelatedAdminTeammate(t *testing.T) {
	sync, gated, teammateID := pendingRoleFixture(t)
	revoked, unsubscribe := sync.Subscribe(teammateID)
	defer unsubscribe()

	if err := sync.SyncOrganization(t.Context(), "org-b"); err != nil {
		t.Fatal(err)
	}
	requireSubscribed(t, revoked, "syncing an unrelated org")

	// A single-org sync that fails leaves that org pending, so it fails closed.
	gated.mu.Lock()
	gated.onEntry = func(_ context.Context, orgID string) error {
		if orgID == "org-b" {
			return errors.New("org-b unavailable")
		}
		return nil
	}
	gated.mu.Unlock()
	if err := sync.SyncOrganization(t.Context(), "org-b"); err == nil {
		t.Fatal("SyncOrganization succeeded despite the org-b failure")
	}
	select {
	case <-revoked:
	default:
		t.Fatal("a failed single-org sync left the narrowed admin teammate authorized")
	}
}
