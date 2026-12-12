package daemonrpc

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/domain/rpcerr"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
)

type deviceJoinRPC struct {
	bossanovav1connect.DaemonServiceClient
	denyReq *pb.DenyDeviceJoinRequestRequest
	denyErr error
}

func (f *deviceJoinRPC) DenyDeviceJoinRequest(_ context.Context, req *connect.Request[pb.DenyDeviceJoinRequestRequest]) (*connect.Response[pb.DenyDeviceJoinRequestResponse], error) {
	f.denyReq = req.Msg
	if f.denyErr != nil {
		return nil, f.denyErr
	}
	return connect.NewResponse(&pb.DenyDeviceJoinRequestResponse{}), nil
}

func TestDeviceApprovalDeadline(t *testing.T) {
	if got := deadlineFor(bossanovav1connect.DaemonServiceBeginDeviceJoinApprovalProcedure); got != slowRPCDeadline {
		t.Fatalf("comparison exchange deadline = %v, want slow RPC deadline %v", got, slowRPCDeadline)
	}
}

func TestLocalClientDenyDeviceJoinRequest(t *testing.T) {
	rpc := &deviceJoinRPC{}
	client := &LocalClient{rpc: rpc}

	req := &pb.DenyDeviceJoinRequestRequest{Id: "join-123"}
	if err := client.DenyDeviceJoinRequest(t.Context(), req); err != nil {
		t.Fatalf("DenyDeviceJoinRequest() error = %v, want nil", err)
	}
	if rpc.denyReq.GetId() != "join-123" {
		t.Fatalf("forwarded id = %q, want %q", rpc.denyReq.GetId(), "join-123")
	}

	rpc.denyErr = connect.NewError(connect.CodeFailedPrecondition, errors.New("device join request expired"))
	err := client.DenyDeviceJoinRequest(t.Context(), req)
	if err == nil {
		t.Fatal("DenyDeviceJoinRequest() error = nil, want wrapped RPC error")
	}
	if got := rpcerr.KindOf(err); got != rpcerr.FailedPrecondition {
		t.Fatalf("rpcerr.KindOf(err) = %v, want %v", got, rpcerr.FailedPrecondition)
	}
}
