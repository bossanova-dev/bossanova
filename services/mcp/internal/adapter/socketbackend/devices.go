package socketbackend

import (
	"context"
	"errors"
	"os"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/cloudorigin"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/bossmcp"
)

var _ bossmcp.DeviceBackend = (*Backend)(nil)

func (b *Backend) DeviceApprovalOrigin(ctx context.Context) (string, error) {
	if origin := os.Getenv("BOSS_CLOUD_RETURN_URL"); origin != "" {
		return origin, nil
	}
	res, err := b.rpc.GetAuthState(ctx, connect.NewRequest(&pb.GetAuthStateRequest{}))
	if err != nil {
		return "", err
	}
	env, err := cloudorigin.CheckOrchestrator(res.Msg.GetUpstreamOrigin())
	if err != nil {
		return "", err
	}
	switch env.Name {
	case "production":
		return "https://app.bossanova.dev", nil
	case "staging":
		return "https://app-staging.bossanova.dev", nil
	default:
		return "", errors.New("no device approval app for daemon's cloud environment")
	}
}

func (b *Backend) ListRosterDevices(ctx context.Context) (*pb.ListRosterDevicesResponse, error) {
	res, err := b.rpc.ListRosterDevices(ctx, connect.NewRequest(&pb.ListRosterDevicesRequest{}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (b *Backend) RequestDeviceJoin(ctx context.Context, req *pb.RequestDeviceJoinRequest) (*pb.RequestDeviceJoinResponse, error) {
	res, err := b.rpc.RequestDeviceJoin(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (b *Backend) GetDeviceJoinRequest(ctx context.Context, req *pb.GetLocalDeviceJoinRequestRequest) (*pb.GetLocalDeviceJoinRequestResponse, error) {
	res, err := b.rpc.GetDeviceJoinRequest(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}
