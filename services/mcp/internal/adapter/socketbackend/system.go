package socketbackend

import (
	"context"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/bossmcp"
)

var (
	_ bossmcp.SetupCheckBackend    = (*Backend)(nil)
	_ bossmcp.SetupDecisionBackend = (*Backend)(nil)
	_ bossmcp.AgentRunCostBackend  = (*Backend)(nil)
)

// --- Diagnostics ---

func (b *Backend) ListSetupChecks(ctx context.Context, repoID, workspacePath string) (*pb.ListSetupChecksResponse, error) {
	resp, err := b.rpc.ListSetupChecks(ctx, connect.NewRequest(&pb.ListSetupChecksRequest{
		RepoId:        repoID,
		WorkspacePath: workspacePath,
	}))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (b *Backend) SetSetupCheckDecision(ctx context.Context, req *pb.SetSetupCheckDecisionRequest) (*pb.SetSetupCheckDecisionResponse, error) {
	resp, err := b.rpc.SetSetupCheckDecision(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (b *Backend) MarkSetupChecksReviewed(ctx context.Context, repoID, workspacePath string) (*pb.MarkSetupChecksReviewedResponse, error) {
	resp, err := b.rpc.MarkSetupChecksReviewed(ctx, connect.NewRequest(&pb.MarkSetupChecksReviewedRequest{
		RepoId:        repoID,
		WorkspacePath: workspacePath,
	}))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (b *Backend) ListCheckSnapshots(ctx context.Context, sessionID string, limit int32) (*pb.ListCheckSnapshotsResponse, error) {
	resp, err := b.rpc.ListCheckSnapshots(ctx, connect.NewRequest(&pb.ListCheckSnapshotsRequest{
		SessionId: sessionID,
		Limit:     limit,
	}))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (b *Backend) RepairDoctor(ctx context.Context) (*pb.RepairDoctorResponse, error) {
	resp, err := b.rpc.RepairDoctor(ctx, connect.NewRequest(&pb.RepairDoctorRequest{}))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (b *Backend) StartRepairWorkflow(ctx context.Context) (*pb.StartRepairWorkflowResponse, error) {
	resp, err := b.rpc.StartRepairWorkflow(ctx, connect.NewRequest(&pb.StartRepairWorkflowRequest{}))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (b *Backend) ListAgents(ctx context.Context) ([]*pb.AgentInfo, error) {
	resp, err := b.rpc.ListAgents(ctx, connect.NewRequest(&pb.ListAgentsRequest{}))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetAgents(), nil
}

func (b *Backend) ListPlugins(ctx context.Context) ([]*pb.InstalledPlugin, error) {
	resp, err := b.rpc.ListPlugins(ctx, connect.NewRequest(&pb.ListPluginsRequest{}))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetPlugins(), nil
}

// --- Global Settings ---

func (b *Backend) GetSettings(ctx context.Context) (*pb.GlobalSettings, error) {
	resp, err := b.rpc.GetSettings(ctx, connect.NewRequest(&pb.GetSettingsRequest{}))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetSettings(), nil
}

func (b *Backend) UpdateSettings(ctx context.Context, req *pb.UpdateSettingsRequest) (*pb.GlobalSettings, error) {
	resp, err := b.rpc.UpdateSettings(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetSettings(), nil
}

func (b *Backend) ApplySetupCheck(ctx context.Context, checkID, repoID, workspacePath string) (*pb.ApplySetupCheckResponse, error) {
	resp, err := b.rpc.ApplySetupCheck(ctx, connect.NewRequest(&pb.ApplySetupCheckRequest{CheckId: checkID, RepoId: repoID, WorkspacePath: workspacePath}))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

var _ bossmcp.SetupApplyBackend = (*Backend)(nil)

func (b *Backend) GetAgentRunCost(ctx context.Context, req *pb.GetRunCostRequest) (*pb.GetRunCostResponse, error) {
	resp, err := b.rpc.GetRunCost(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}
