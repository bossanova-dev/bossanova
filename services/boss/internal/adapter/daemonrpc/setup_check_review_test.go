package daemonrpc

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/domain/rpcerr"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type setupCheckReviewDaemonRPC struct {
	bossanovav1connect.DaemonServiceClient
	gotReq *pb.MarkSetupChecksReviewedRequest
	resp   *pb.MarkSetupChecksReviewedResponse
	err    error
}

func (f *setupCheckReviewDaemonRPC) MarkSetupChecksReviewed(_ context.Context, req *connect.Request[pb.MarkSetupChecksReviewedRequest]) (*connect.Response[pb.MarkSetupChecksReviewedResponse], error) {
	f.gotReq = req.Msg
	if f.err != nil {
		return nil, f.err
	}
	return connect.NewResponse(f.resp), nil
}

func TestLocalClient_MarkSetupChecksReviewed(t *testing.T) {
	wantResp := &pb.MarkSetupChecksReviewedResponse{
		ReviewedAt:         timestamppb.New(time.Date(2026, 11, 28, 3, 0, 0, 0, time.UTC)),
		RepoId:             "repo-1",
		ReviewedCheckCount: 8,
		WrittenPath:        "/home/user/.bossanova/settings.json",
	}
	f := &setupCheckReviewDaemonRPC{resp: wantResp}
	c := &LocalClient{rpc: f}

	req := &pb.MarkSetupChecksReviewedRequest{
		WorkspacePath: "/work/repo",
	}
	got, err := c.MarkSetupChecksReviewed(t.Context(), req)
	if err != nil {
		t.Fatalf("MarkSetupChecksReviewed() error = %v", err)
	}
	if got != wantResp {
		t.Fatalf("MarkSetupChecksReviewed() = %+v, want %+v", got, wantResp)
	}
	if f.gotReq != req {
		t.Fatalf("forwarded request = %+v, want %+v", f.gotReq, req)
	}

	if d := deadlineFor(bossanovav1connect.DaemonServiceMarkSetupChecksReviewedProcedure); d != defaultRPCDeadline {
		t.Fatalf("deadlineFor(MarkSetupChecksReviewed) = %v, want defaultRPCDeadline %v", d, defaultRPCDeadline)
	}

	f.err = connect.NewError(connect.CodeInvalidArgument, errors.New("set at most one of repo_id or workspace_path"))
	got, err = c.MarkSetupChecksReviewed(t.Context(), req)
	if got != nil {
		t.Fatalf("response on error = %+v, want nil", got)
	}
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("connect.CodeOf(err) = %v, want %v (err=%v)", connect.CodeOf(err), connect.CodeInvalidArgument, err)
	}
	if rpcerr.KindOf(err) != rpcerr.InvalidArgument {
		t.Fatalf("rpcerr.KindOf(err) = %v, want %v (err=%v)", rpcerr.KindOf(err), rpcerr.InvalidArgument, err)
	}
}
