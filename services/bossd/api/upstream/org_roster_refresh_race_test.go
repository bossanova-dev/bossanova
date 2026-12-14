package upstream

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	org "github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// listGatedClient can pause an epoch refresh inside ListOrganizations, after it
// has held the teammate subscribers, and can replace the listed organizations.
type listGatedClient struct {
	*gatedMultiOrgClient
	entered chan struct{}
	release chan struct{}
	ids     []string
}

func (c *listGatedClient) ListOrganizations(ctx context.Context, req *connect.Request[pb.ListOrganizationsRequest]) (*connect.Response[pb.ListOrganizationsResponse], error) {
	if c.entered != nil {
		c.entered <- struct{}{}
		<-c.release
	}
	if c.ids == nil {
		return c.gatedMultiOrgClient.ListOrganizations(ctx, req)
	}
	orgs := make([]*pb.Organization, 0, len(c.ids))
	for _, id := range c.ids {
		orgs = append(orgs, &pb.Organization{Id: id})
	}
	return connect.NewResponse(&pb.ListOrganizationsResponse{Organizations: orgs}), nil
}

func failOrgBOnce(gated *gatedMultiOrgClient) {
	const orgID = "org-b"
	gated.mu.Lock()
	defer gated.mu.Unlock()
	failed := false
	gated.onEntry = func(_ context.Context, id string) error {
		if id == orgID && !failed {
			failed = true
			return errors.New(orgID + " unavailable")
		}
		return nil
	}
}

func requireAdmin(t *testing.T, sync *OrganizationRosterSync, teammateID string) {
	t.Helper()
	approval, err := sync.Get(t.Context(), teammateID)
	if err != nil || approval.TeammateRole != string(org.RoleAdmin) {
		t.Fatalf("teammate = %+v, %v; want admin", approval, err)
	}
}

func TestOrgRosterSingleOrgSyncLeavesInFlightRefreshHeldSubscribers(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail bool
	}{{name: "succeeds"}, {name: "fails", fail: true}} {
		t.Run(tc.name, func(t *testing.T) {
			sync, gated, teammateID := pendingRoleFixture(t)
			revoked, unsubscribe := sync.Subscribe(teammateID)
			defer unsubscribe()
			client := &listGatedClient{gatedMultiOrgClient: gated, entered: make(chan struct{}), release: make(chan struct{})}
			sync.Client = client

			done := make(chan error, 1)
			go func() { done <- sync.Sync(t.Context()) }()
			<-client.entered
			client.entered = nil
			if tc.fail {
				failOrgBOnce(gated)
			}
			// A join-request lookup for org-b runs while the refresh is listing.
			if err := sync.SyncOrganization(t.Context(), "org-b"); (err != nil) != tc.fail {
				t.Fatalf("SyncOrganization(org-b) = %v, want failure %v", err, tc.fail)
			}
			requireSubscribed(t, revoked, "a single-org sync during a refresh")

			close(client.release)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			requireSubscribed(t, revoked, "the refresh that settled")
			requireAdmin(t, sync, teammateID)
		})
	}
}

func TestOrgRosterSingleOrgSyncKeepsItsUnchangedAdminTeammate(t *testing.T) {
	sync, _, teammateID := pendingRoleFixture(t)
	revoked, unsubscribe := sync.Subscribe(teammateID)
	defer unsubscribe()

	if err := sync.SyncOrganization(t.Context(), "org-a"); err != nil {
		t.Fatal(err)
	}
	requireSubscribed(t, revoked, "re-syncing the teammate's unchanged org")
	requireAdmin(t, sync, teammateID)
}

func TestOrgRosterRetriedRefreshDropsVanishedPendingOrg(t *testing.T) {
	sync, gated, teammateID := pendingRoleFixture(t)
	failOrgBOnce(gated)
	if err := sync.Sync(t.Context()); err == nil {
		t.Fatal("refresh succeeded despite the org-b failure")
	}

	// The retry reuses the epoch, and the listing no longer names org-b.
	sync.Client = &listGatedClient{gatedMultiOrgClient: gated, ids: []string{"org-a"}}
	if err := sync.refreshPending(t.Context()); err != nil {
		t.Fatal(err)
	}
	requireAdmin(t, sync, teammateID)
}
