package apiversion

import (
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
)

// DeviceJoinOrganizationOwnerChange versions the widening of device join-request listing
// (and get/respond access, handler-gated via IsOrganizationOwnerDeviceJoinApproval)
// to include organization members' live join requests for organization owners at
// V20261112.
//
// Older clients pinned below V20261112 were built assuming every returned join
// request belongs to the caller's own personal device roster; approving another
// user's request would append the member's device onto the owner's own roster.
// For older pins, this transform filters out entries with is_other_user == true.
type DeviceJoinOrganizationOwnerChange struct{}

func (DeviceJoinOrganizationOwnerChange) Version() Version { return V20261112 }

func (DeviceJoinOrganizationOwnerChange) TransformResponse(method string, msg any) {
	switch method {
	case bossanovav1connect.OrchestratorServiceListDeviceJoinRequestsProcedure:
		if resp, ok := msg.(*pb.ListDeviceJoinRequestsResponse); ok && resp != nil {
			resp.JoinRequests = filterOwnDeviceJoinRequests(resp.JoinRequests)
		}
	case bossanovav1connect.OrchestratorServiceListDaemonDeviceJoinRequestsProcedure:
		if resp, ok := msg.(*pb.ListDaemonDeviceJoinRequestsResponse); ok && resp != nil {
			resp.JoinRequests = filterOwnDeviceJoinRequests(resp.JoinRequests)
		}
	}
}

func filterOwnDeviceJoinRequests(list []*pb.DeviceJoinRequest) []*pb.DeviceJoinRequest {
	if len(list) == 0 {
		return list
	}
	hasOther := false
	for _, jr := range list {
		if jr.GetIsOtherUser() {
			hasOther = true
			break
		}
	}
	if !hasOther {
		return list
	}
	out := make([]*pb.DeviceJoinRequest, 0, len(list))
	for _, jr := range list {
		if !jr.GetIsOtherUser() {
			out = append(out, jr)
		}
	}
	return out
}
