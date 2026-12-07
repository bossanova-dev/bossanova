package upstream

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/clocktest"
	"github.com/recurser/bossalib/kit/config"
)

type retryingOrganizationClient struct {
	bossanovav1connect.OrchestratorServiceClient
	cloud         *organizationSyncCloud
	entered       chan struct{}
	release       chan struct{}
	calls         int
	entryCalls    int
	beforeMembers func()
	beforeList    func(context.Context) error
	uninitialized string
	listed        []*pb.Organization
}

func (c *retryingOrganizationClient) ListOrganizations(ctx context.Context, req *connect.Request[pb.ListOrganizationsRequest]) (*connect.Response[pb.ListOrganizationsResponse], error) {
	if c.beforeList != nil {
		if err := c.beforeList(ctx); err != nil {
			return nil, err
		}
	}
	if c.listed != nil {
		return connect.NewResponse(&pb.ListOrganizationsResponse{Organizations: c.listed}), nil
	}
	return c.cloud.ListOrganizations(ctx, req)
}

func (c *retryingOrganizationClient) ListOrganizationRosterEntries(ctx context.Context, req *connect.Request[pb.ListOrganizationRosterEntriesRequest]) (*connect.Response[pb.ListOrganizationRosterEntriesResponse], error) {
	c.entryCalls++
	if req.Msg.GetOrganizationId() == c.uninitialized {
		return connect.NewResponse(&pb.ListOrganizationRosterEntriesResponse{}), nil
	}
	return c.cloud.ListOrganizationRosterEntries(ctx, req)
}

func TestOrgRosterRefreshRetryPreservesHealthyOrganization(t *testing.T) {
	roster, cloud, _, _, teammate := organizationSyncFixture(t)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		retryEntered, retryRelease := make(chan struct{}), make(chan struct{})
		lists := 0
		client := &retryingOrganizationClient{
			OrchestratorServiceClient: roster.Client, cloud: cloud,
			listed: []*pb.Organization{{Id: "org"}, {Id: "uninitialized"}}, uninitialized: "uninitialized",
			beforeMembers: func() {},
			beforeList: func(ctx context.Context) error {
				lists++
				if lists != 2 {
					return nil
				}
				close(retryEntered)
				select {
				case <-retryRelease:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			},
		}
		roster.Client = client
		if err := roster.requestRefresh(); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() { defer close(done); roster.runRefreshes(ctx) }()
		defer func() { cancel(); <-done }()
		synctest.Wait()
		if _, err := roster.Get(ctx, teammate.Devices()[0].ID); err != nil {
			t.Fatalf("healthy organization unavailable after first refresh: %v", err)
		}
		time.Sleep(time.Second)
		<-retryEntered
		if _, err := roster.Get(ctx, teammate.Devices()[0].ID); err != nil {
			t.Fatalf("unrelated failed organization retry cleared healthy authority: %v", err)
		}
		close(retryRelease)
		synctest.Wait()
		if client.entryCalls != 3 {
			t.Fatalf("retry fetched an already verified organization: %d requests", client.entryCalls)
		}
		if err := roster.requestRefresh(); err != nil {
			t.Fatal(err)
		}
		if _, err := roster.Get(ctx, teammate.Devices()[0].ID); err == nil {
			t.Fatal("new notification retained healthy authority before refresh")
		}
	})
}

func (c *retryingOrganizationClient) ListOrganizationMemberRosters(ctx context.Context, req *connect.Request[pb.ListOrganizationMemberRostersRequest]) (*connect.Response[pb.ListOrganizationMemberRostersResponse], error) {
	c.calls++
	if c.beforeMembers != nil {
		c.beforeMembers()
		return c.cloud.ListOrganizationMemberRosters(ctx, req)
	}
	if c.calls == 1 {
		close(c.entered)
		select {
		case <-c.release:
			return nil, errors.New("transient roster outage")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return c.cloud.ListOrganizationMemberRosters(ctx, req)
}

func TestOrgRosterRefreshNotificationSupersedesWholeBatch(t *testing.T) {
	roster, cloud, _, _, teammate := organizationSyncFixture(t)
	if err := roster.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	client := &retryingOrganizationClient{OrchestratorServiceClient: roster.Client, cloud: cloud, listed: []*pb.Organization{{Id: "org"}, {Id: "other-org"}}}
	client.beforeMembers = func() {
		if err := roster.requestRefresh(); err != nil {
			t.Fatal(err)
		}
	}
	roster.Client = client
	if err := roster.Sync(t.Context()); err == nil {
		t.Fatal("superseded multi-organization refresh succeeded")
	}
	if client.entryCalls != 1 {
		t.Fatal("superseded refresh fetched a later organization")
	}
	if _, err := roster.Get(t.Context(), teammate.Devices()[0].ID); err == nil {
		t.Fatal("superseded refresh restored teammate authority")
	}
}

func TestOrgRosterRefreshOffReaderRetriesAndJoins(t *testing.T) {
	roster, cloud, _, key, teammate := organizationSyncFixture(t)
	if err := roster.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		client := &retryingOrganizationClient{OrchestratorServiceClient: roster.Client, cloud: cloud, entered: make(chan struct{}), release: make(chan struct{})}
		roster.Client = client
		controls, handler, _ := targetClient()
		controls.organizationRoster = roster
		fixture := newProofKeyFixture(t, config.CloudControlSigned)
		fixture.client.viewerCommands = NewViewerCommandVerifier(RosterCommandKeys{Teammates: roster}, newViewerCommandNonceStub(), proofKeyDaemon, clocktest.New(fixture.now))
		push := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_OrganizationRosterHead{OrganizationRosterHead: &pb.OrganizationRosterHeadCommand{OrganizationId: "org"}}}
		if result := controls.dispatchCommand(ctx, push, nil).GetResult(); !result.GetOk() {
			t.Fatal(result)
		}
		done := controls.startOrganizationRefresh(ctx)
		defer func() { cancel(); <-done }()
		<-client.entered
		if result := controls.dispatchCommand(ctx, &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "sa"}}}, nil).GetResult(); !result.GetOk() || handler.stopCalls.Load() != 1 {
			t.Fatalf("owner command stalled/refused during roster fetch: %v", result)
		}
		if result := fixture.dispatch(t, fixture.signed(t, key, proofKeyDaemon, teammate.Devices()[0].ID, proofKeyNonce(101), proofKeyHead)); result.GetOk() {
			t.Fatal("pending network refresh admitted teammate")
		}
		close(client.release)
		synctest.Wait()
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if client.calls < 2 {
			t.Fatal("failed refresh was not retried")
		}
		if result := fixture.dispatch(t, fixture.signed(t, key, proofKeyDaemon, teammate.Devices()[0].ID, proofKeyNonce(102), proofKeyHead)); !result.GetOk() {
			t.Fatalf("retry did not restore valid teammate: %v", result)
		}
	})
}
