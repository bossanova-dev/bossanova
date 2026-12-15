package daemonrpc

import (
	"context"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func (c *LocalClient) ListRosterDevices(ctx context.Context) (*pb.ListRosterDevicesResponse, error) {
	return unaryMsg(c.rpc.ListRosterDevices(ctx, connect.NewRequest(&pb.ListRosterDevicesRequest{})))
}
func (c *LocalClient) ListDeviceJoinRequests(ctx context.Context) (*pb.ListLocalDeviceJoinRequestsResponse, error) {
	return unaryMsg(c.rpc.ListDeviceJoinRequests(ctx, connect.NewRequest(&pb.ListLocalDeviceJoinRequestsRequest{})))
}
func (c *LocalClient) RequestDeviceJoin(ctx context.Context, r *pb.RequestDeviceJoinRequest) (*pb.RequestDeviceJoinResponse, error) {
	return unaryMsg(c.rpc.RequestDeviceJoin(ctx, connect.NewRequest(r)))
}
func (c *LocalClient) GetDeviceJoinRequest(ctx context.Context, r *pb.GetLocalDeviceJoinRequestRequest) (*pb.GetLocalDeviceJoinRequestResponse, error) {
	return unaryMsg(c.rpc.GetDeviceJoinRequest(ctx, connect.NewRequest(r)))
}
func (c *LocalClient) BeginDeviceJoinApproval(ctx context.Context, r *pb.BeginDeviceJoinApprovalRequest) (*pb.BeginDeviceJoinApprovalResponse, error) {
	return unaryMsg(c.rpc.BeginDeviceJoinApproval(ctx, connect.NewRequest(r)))
}
func (c *LocalClient) ConfirmDeviceJoinApproval(ctx context.Context, r *pb.ConfirmDeviceJoinApprovalRequest) error {
	_, e := c.rpc.ConfirmDeviceJoinApproval(ctx, connect.NewRequest(r))
	return rpcerror.WrapError(e)
}
func (c *LocalClient) DenyDeviceJoinRequest(ctx context.Context, r *pb.DenyDeviceJoinRequestRequest) error {
	_, e := c.rpc.DenyDeviceJoinRequest(ctx, connect.NewRequest(r))
	return rpcerror.WrapError(e)
}
func (c *LocalClient) RevokeRosterDevice(ctx context.Context, r *pb.RevokeRosterDeviceRequest) error {
	_, e := c.rpc.RevokeRosterDevice(ctx, connect.NewRequest(r))
	return rpcerror.WrapError(e)
}

func (c *LocalClient) SetRecoveryKey(ctx context.Context, r *pb.SetRecoveryKeyRequest) error {
	_, err := c.rpc.SetRecoveryKey(ctx, connect.NewRequest(r))
	return rpcerror.WrapError(err)
}
func (c *LocalClient) PrepareRecoveryAdd(ctx context.Context, r *pb.PrepareRecoveryAddRequest) (*pb.PrepareRecoveryAddResponse, error) {
	return unaryMsg(c.rpc.PrepareRecoveryAdd(ctx, connect.NewRequest(r)))
}
func (c *LocalClient) SubmitRecoveryAdd(ctx context.Context, r *pb.SubmitRecoveryAddRequest) error {
	_, err := c.rpc.SubmitRecoveryAdd(ctx, connect.NewRequest(r))
	return rpcerror.WrapError(err)
}

func (c *LocalClient) TrustRosterReset(ctx context.Context, r *pb.TrustRosterResetRequest) (*pb.TrustRosterResetResponse, error) {
	return unaryMsg(c.rpc.TrustRosterReset(ctx, connect.NewRequest(r)))
}
