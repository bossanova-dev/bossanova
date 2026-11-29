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

type setupCheckDecisionDaemonRPC struct {
	bossanovav1connect.DaemonServiceClient
	gotReq *pb.SetSetupCheckDecisionRequest
	resp   *pb.SetSetupCheckDecisionResponse
	err    error
}

func (f *setupCheckDecisionDaemonRPC) SetSetupCheckDecision(_ context.Context, req *connect.Request[pb.SetSetupCheckDecisionRequest]) (*connect.Response[pb.SetSetupCheckDecisionResponse], error) {
	f.gotReq = req.Msg
	if f.err != nil {
		return nil, f.err
	}
	return connect.NewResponse(f.resp), nil
}

func TestLocalClient_SetSetupCheckDecision(t *testing.T) {
	wantResp := &pb.SetSetupCheckDecisionResponse{
		Scope:       pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_REPO,
		WrittenPath: "/work/repo/.boss-project.json",
		IsChanged:   true,
	}
	f := &setupCheckDecisionDaemonRPC{resp: wantResp}
	c := &LocalClient{rpc: f}

	req := &pb.SetSetupCheckDecisionRequest{
		CheckId:       "dependabot",
		Action:        pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE,
		Reason:        "We use Renovate.",
		WorkspacePath: "/work/repo",
	}
	got, err := c.SetSetupCheckDecision(t.Context(), req)
	if err != nil {
		t.Fatalf("SetSetupCheckDecision() error = %v", err)
	}
	if got != wantResp {
		t.Fatalf("SetSetupCheckDecision() = %+v, want %+v", got, wantResp)
	}
	if f.gotReq != req {
		t.Fatalf("forwarded request = %+v, want %+v", f.gotReq, req)
	}

	f.err = connect.NewError(connect.CodeFailedPrecondition, errors.New("unknown keys in .boss-project.json"))
	got, err = c.SetSetupCheckDecision(t.Context(), req)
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
