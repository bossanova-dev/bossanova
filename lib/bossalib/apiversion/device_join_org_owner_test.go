package apiversion

import (
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
)

func TestDeviceJoinOrgOwnerChange_FiltersOtherUserRequestsForOlderPins(t *testing.T) {
	t.Parallel()
	changes := ProductionChanges()

	makeRequests := func() []*pb.DeviceJoinRequest {
		return []*pb.DeviceJoinRequest{
			{Id: "jr-own", IsOtherUser: false},
			{Id: "jr-member", IsOtherUser: true, OrganizationId: "org_1"},
		}
	}

	t.Run("ListDeviceJoinRequests down-converts below V20261112", func(t *testing.T) {
		t.Parallel()
		resp := &pb.ListDeviceJoinRequestsResponse{JoinRequests: makeRequests()}
		changes.Apply(bossanovav1connect.OrchestratorServiceListDeviceJoinRequestsProcedure, resp, V20261111)
		if len(resp.JoinRequests) != 1 || resp.JoinRequests[0].GetId() != "jr-own" {
			t.Fatalf("got %+v, want only jr-own", resp.JoinRequests)
		}
	})

	t.Run("ListDeviceJoinRequests preserves other-user entries at V20261112", func(t *testing.T) {
		t.Parallel()
		resp := &pb.ListDeviceJoinRequestsResponse{JoinRequests: makeRequests()}
		changes.Apply(bossanovav1connect.OrchestratorServiceListDeviceJoinRequestsProcedure, resp, V20261112)
		if len(resp.JoinRequests) != 2 {
			t.Fatalf("got %d join requests, want 2", len(resp.JoinRequests))
		}
	})

	t.Run("ListDaemonDeviceJoinRequests down-converts below V20261112", func(t *testing.T) {
		t.Parallel()
		resp := &pb.ListDaemonDeviceJoinRequestsResponse{JoinRequests: makeRequests()}
		changes.Apply(bossanovav1connect.OrchestratorServiceListDaemonDeviceJoinRequestsProcedure, resp, V20261111)
		if len(resp.JoinRequests) != 1 || resp.JoinRequests[0].GetId() != "jr-own" {
			t.Fatalf("got %+v, want only jr-own", resp.JoinRequests)
		}
	})

	t.Run("ListDaemonDeviceJoinRequests preserves other-user entries at V20261112", func(t *testing.T) {
		t.Parallel()
		resp := &pb.ListDaemonDeviceJoinRequestsResponse{JoinRequests: makeRequests()}
		changes.Apply(bossanovav1connect.OrchestratorServiceListDaemonDeviceJoinRequestsProcedure, resp, V20261112)
		if len(resp.JoinRequests) != 2 {
			t.Fatalf("got %d join requests, want 2", len(resp.JoinRequests))
		}
	})
}
