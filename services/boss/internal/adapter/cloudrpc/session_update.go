package cloudrpc

import pb "github.com/recurser/bossalib/gen/bossanova/v1"

// localOnlyUpdate names the command behind a part of req the orchestrator's
// proxy does not carry, or "", so the call says so rather than drop it.
func localOnlyUpdate(req *pb.UpdateSessionRequest) string {
	switch {
	case req.EpicTrackerId != nil:
		return "set-parent"
	case req.StackOn != nil:
		return "stack-on"
	case req.Split != nil:
		return "split"
	case req.Fold != nil:
		return "fold"
	case req.SameCode != nil:
		return "same-code"
	}
	return ""
}
