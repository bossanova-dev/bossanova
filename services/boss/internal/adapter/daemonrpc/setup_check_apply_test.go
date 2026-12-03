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

type setupApplyDaemonRPC struct {
	bossanovav1connect.DaemonServiceClient
	gotReq *pb.ApplySetupCheckRequest
	resp   *pb.ApplySetupCheckResponse
	err    error
}

func (f *setupApplyDaemonRPC) ApplySetupCheck(_ context.Context, req *connect.Request[pb.ApplySetupCheckRequest]) (*connect.Response[pb.ApplySetupCheckResponse], error) {
	f.gotReq = req.Msg
	if f.err != nil {
		return nil, f.err
	}
	return connect.NewResponse(f.resp), nil
}

func TestLocalClient_ApplySetupCheck(t *testing.T) {
	wantResp := &pb.ApplySetupCheckResponse{Outcome: pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_ALREADY_OK, RepoId: "r"}
	f := &setupApplyDaemonRPC{resp: wantResp}
	c := &LocalClient{rpc: f}

	req := &pb.ApplySetupCheckRequest{
		CheckId:       "dependabot",
		WorkspacePath: "/work/repo",
	}
	got, err := c.ApplySetupCheck(t.Context(), req)
	if err != nil {
		t.Fatalf("ApplySetupCheck() error = %v", err)
	}
	if got != wantResp {
		t.Fatalf("ApplySetupCheck() = %+v, want %+v", got, wantResp)
	}
	if f.gotReq != req {
		t.Fatalf("forwarded request = %+v, want %+v", f.gotReq, req)
	}

	f.err = connect.NewError(connect.CodeFailedPrecondition, errors.New("unknown keys in .boss-project.json"))
	got, err = c.ApplySetupCheck(t.Context(), req)
	if got != nil {
		t.Fatalf("response on error = %+v, want nil", got)
	}
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("connect.CodeOf(err) = %v, want %v (err=%v)", connect.CodeOf(err), connect.CodeFailedPrecondition, err)
	}
	if rpcerr.KindOf(err) != rpcerr.FailedPrecondition {
		t.Fatalf("rpcerr.KindOf(err) = %v, want %v (err=%v)", rpcerr.KindOf(err), rpcerr.FailedPrecondition, err)
	}
}
