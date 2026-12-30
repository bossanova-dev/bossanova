package apiversion

import (
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
)

// convertCloudAccessStatus replaces the CloudAccessStatus on every
// OrchestratorService response that carries one. It is a no-op for any other
// method or payload type.
func convertCloudAccessStatus(method string, msg any, convert func(*pb.CloudAccessStatus) *pb.CloudAccessStatus) {
	switch method {
	case bossanovav1connect.OrchestratorServiceGetCloudAccessStatusProcedure:
		if m, ok := msg.(*pb.GetCloudAccessStatusResponse); ok {
			m.Status = convert(m.GetStatus())
		}
	case bossanovav1connect.OrchestratorServiceCreateCheckoutSessionProcedure:
		if m, ok := msg.(*pb.CreateCheckoutSessionResponse); ok {
			m.Status = convert(m.GetStatus())
		}
	case bossanovav1connect.OrchestratorServiceRefreshCloudEntitlementsProcedure:
		if m, ok := msg.(*pb.RefreshCloudEntitlementsResponse); ok {
			m.Status = convert(m.GetStatus())
		}
	case bossanovav1connect.OrchestratorServiceTakeFreeClientPlaceProcedure:
		if m, ok := msg.(*pb.TakeFreeClientPlaceResponse); ok {
			m.Status = convert(m.GetStatus())
		}
	case bossanovav1connect.OrchestratorServiceTakeFreeDaemonPlaceProcedure:
		if m, ok := msg.(*pb.TakeFreeDaemonPlaceResponse); ok {
			m.Status = convert(m.GetStatus())
		}
	}
}
