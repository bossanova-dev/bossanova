package upstream

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	org "github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func requireRevoked(t *testing.T, revoked <-chan struct{}, label string) {
	t.Helper()
	select {
	case <-revoked:
	default:
		t.Fatalf("%s left the teammate subscriber authorized", label)
	}
}

func requireRole(t *testing.T, sync *OrganizationRosterSync, teammateID string, want org.Role, label string) {
	t.Helper()
	approval, err := sync.Get(t.Context(), teammateID)
	if err != nil || approval.TeammateRole != string(want) {
		t.Fatalf("%s: teammate = %+v, %v; want %s", label, approval, err, want)
	}
}

// A sync of the teammate's org settles its hold even when an unrelated org is
// still pending from an earlier failed sync that no sync owns any more.
func TestOrgRosterSingleOrgSyncSettlesWhileFailedOrgStaysPending(t *testing.T) {
	w := newPendingRoleWorld(t)
	failOrgBOnce(w.gated)
	if err := w.sync.SyncOrganization(t.Context(), "org-b"); err == nil {
		t.Fatal("SyncOrganization(org-b) succeeded despite the injected failure")
	}
	revoked, unsubscribe := w.sync.Subscribe(w.teammateID)
	defer unsubscribe()
	requireRole(t, w.sync, w.teammateID, org.RoleMember, "with org-b pending")

	w.removeOrgMember(t, "org-a", "teammate")
	if err := w.sync.SyncOrganization(t.Context(), "org-a"); err != nil {
		t.Fatal(err)
	}
	requireRevoked(t, revoked, "removing the teammate from org-a")
}

// failingListGate pauses ListOrganizations until released, then fails it.
type failingListGate struct {
	*gatedMultiOrgClient
	entered chan struct{}
	release chan struct{}
}

func (c *failingListGate) ListOrganizations(context.Context, *connect.Request[pb.ListOrganizationsRequest]) (*connect.Response[pb.ListOrganizationsResponse], error) {
	c.entered <- struct{}{}
	<-c.release
	return nil, errors.New("organization list unavailable")
}

// Until a refresh records its organization list, a teammate's role cannot
// account for every organization, so a single-org sync that publishes during
// the listing, or after it fails, grants no more than member.
func TestOrgRosterUnlistedRefreshNarrowsSingleOrgTeammateRole(t *testing.T) {
	sync, gated, teammateID := pendingRoleFixture(t)
	client := &failingListGate{gatedMultiOrgClient: gated, entered: make(chan struct{}), release: make(chan struct{})}
	sync.Client = client

	done := make(chan error, 1)
	go func() { done <- sync.Sync(t.Context()) }()
	<-client.entered
	if err := sync.SyncOrganization(t.Context(), "org-a"); err != nil {
		t.Fatal(err)
	}
	requireRole(t, sync, teammateID, org.RoleMember, "while the refresh is listing")

	close(client.release)
	if err := <-done; err == nil {
		t.Fatal("refresh succeeded despite the failed organization list")
	}
	requireRole(t, sync, teammateID, org.RoleMember, "after the organization list failed")
}

// A hold that saw a broader grant than its settled role revokes, even when its
// earliest authorization matches the settled one.
func TestOrgRosterSettleRevokesBroaderGrantOpenedDuringHold(t *testing.T) {
	sync, _, teammateID := pendingRoleFixture(t)
	revoked, unsubscribe := sync.Subscribe(teammateID)
	defer unsubscribe()

	sync.mu.Lock()
	admin, ok := sync.lookupTeammateLocked("owner", teammateID)
	if !ok || admin.role != org.RoleAdmin {
		sync.mu.Unlock()
		t.Fatalf("teammate = %+v, %v; want admin", admin, ok)
	}
	member := admin
	member.role = org.RoleMember
	member.pendingNarrowed = true
	sync.syncing++
	sync.holdSubscriberLocked(teammateID, member)
	sync.holdSubscriberLocked(teammateID, admin)
	// The settled role is member: org-b's sync failed and left it pending.
	sync.pendingOrgs["org-b"] = struct{}{}
	sync.mu.Unlock()

	sync.endSync()
	requireRevoked(t, revoked, "settling a member hold that also granted admin")
}

// A requested refresh that no remaining refresh loop will run settles its held
// subscribers instead of keeping them open indefinitely.
func TestOrgRosterRefreshWithoutRunnerFailsClosed(t *testing.T) {
	t.Run("loop exits before running the epoch", func(t *testing.T) {
		sync, _, teammateID := pendingRoleFixture(t)
		revoked, unsubscribe := sync.Subscribe(teammateID)
		defer unsubscribe()
		release := sync.registerRefreshRunner()
		if err := sync.requestRefresh(); err != nil {
			t.Fatal(err)
		}
		requireSubscribed(t, revoked, "a refresh owed to a live loop")
		release()
		requireRevoked(t, revoked, "the refresh loop exiting")
	})
	t.Run("request after the loop exited", func(t *testing.T) {
		sync, _, teammateID := pendingRoleFixture(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		<-(&StreamClient{organizationRoster: sync}).startOrganizationRefresh(ctx)
		if err := sync.Sync(t.Context()); err != nil {
			t.Fatal(err)
		}
		requireRole(t, sync, teammateID, org.RoleAdmin, "after re-verifying")

		revoked, unsubscribe := sync.Subscribe(teammateID)
		defer unsubscribe()
		if err := sync.requestRefresh(); err != nil {
			t.Fatal(err)
		}
		requireRevoked(t, revoked, "a roster push with no refresh loop")
	})
}

// A join request can name an org the owner is not listed in. Its failed sync
// never counted toward teammate roles, so it narrows and revokes nothing.
func TestOrgRosterFailedUnlistedOrgSyncKeepsAdminTeammate(t *testing.T) {
	sync, _, teammateID := pendingRoleFixture(t)
	revoked, unsubscribe := sync.Subscribe(teammateID)
	defer unsubscribe()

	if err := sync.SyncOrganization(t.Context(), "org-unlisted"); err == nil {
		t.Fatal("SyncOrganization(org-unlisted) succeeded for an org the cloud does not serve")
	}
	requireSubscribed(t, revoked, "a failed sync of an unlisted org")
	requireAdmin(t, sync, teammateID)
}

// A failed sync of a listed org narrows teammate roles only until the refresh
// loop's retry re-verifies it.
func TestOrgRosterFailedListedOrgSyncQueuesRetry(t *testing.T) {
	sync, gated, teammateID := pendingRoleFixture(t)
	requests := sync.refreshRequests()
	failOrgBOnce(gated)
	if err := sync.SyncOrganization(t.Context(), "org-b"); err == nil {
		t.Fatal("SyncOrganization(org-b) succeeded despite the injected failure")
	}
	requireRole(t, sync, teammateID, org.RoleMember, "with org-b pending")

	select {
	case <-requests:
	default:
		t.Fatal("a failed sync of a listed org queued no retry")
	}
	if err := sync.refreshPending(t.Context()); err != nil {
		t.Fatal(err)
	}
	requireAdmin(t, sync, teammateID)
}
