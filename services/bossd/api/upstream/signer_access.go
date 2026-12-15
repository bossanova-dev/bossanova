package upstream

import (
	"context"

	org "github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/daemoncaps"
	"github.com/recurser/bossd/internal/domain"
)

type deviceAccess uint8

const (
	accessNone deviceAccess = iota
	accessViewer
	accessEditor
)

type signerDecision struct {
	access         deviceAccess
	isTeammate     bool
	canSignRosters bool
}

type signerDecisionKey struct{}

func signerAccess(approval *domain.ViewerDeviceApproval) deviceAccess {
	if approval == nil {
		return accessNone
	}
	if !approval.IsTeammate {
		return accessEditor
	}
	if approval.TeammateRole == string(org.RoleAdmin) {
		return accessEditor
	}
	return accessViewer
}

func signerDecisionFor(approval *domain.ViewerDeviceApproval) signerDecision {
	return signerDecision{
		access:         signerAccess(approval),
		isTeammate:     approval != nil && approval.IsTeammate,
		canSignRosters: approval != nil && approval.CanSignRosters,
	}
}

func withSignerDecision(ctx context.Context, d signerDecision) context.Context {
	return context.WithValue(ctx, signerDecisionKey{}, d)
}

func signerDecisionFromContext(ctx context.Context) (signerDecision, bool) {
	d, ok := ctx.Value(signerDecisionKey{}).(signerDecision)
	return d, ok
}

func signerIsEditor(ctx context.Context) bool {
	if d, ok := signerDecisionFromContext(ctx); ok {
		return d.access == accessEditor
	}
	return domain.HasVerifiedViewerCommand(ctx)
}

func signerMayRunCommand(d signerDecision, cmd *pb.OrchestratorCommand) bool {
	if d.access == accessNone {
		return false
	}
	if d.isTeammate {
		return daemoncaps.TeammateMayRun(cmd)
	}
	switch d.access {
	case accessEditor:
		return true
	case accessViewer:
		access, ok := daemoncaps.OrchestratorCommandAccess(cmd)
		return ok && access == daemoncaps.AccessObserve
	default:
		return false
	}
}

func signerAccessRefusal(cmd *pb.OrchestratorCommand, d signerDecision) *pb.DaemonEvent {
	msg := "viewer scope does not permit this command"
	if d.isTeammate {
		msg = "teammate scope does not permit this command"
	}
	return commandErrCode(cmd.GetCommandId(), msg, pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED)
}
