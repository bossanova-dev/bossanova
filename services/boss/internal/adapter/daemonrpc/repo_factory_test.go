package daemonrpc

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
)

type repoFactoryDaemonRPC struct {
	bossanovav1connect.DaemonServiceClient
	req  *pb.GetRepoFactoryRequest
	resp *pb.GetRepoFactoryResponse
	err  error
}

func (f *repoFactoryDaemonRPC) GetRepoFactory(_ context.Context, req *connect.Request[pb.GetRepoFactoryRequest]) (*connect.Response[pb.GetRepoFactoryResponse], error) {
	f.req = req.Msg
	if f.err != nil {
		return nil, f.err
	}
	return connect.NewResponse(f.resp), nil
}

func TestLocalGetRepoFactory(t *testing.T) {
	t.Parallel()
	f := &repoFactoryDaemonRPC{
		resp: &pb.GetRepoFactoryResponse{
			Stages:   []*pb.RepoFactoryStage{{Stage: "plan", State: pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_ENABLED}},
			Settings: &pb.RepoSettings{Id: "repo-1", MergeStrategy: pb.MergeStrategy_MERGE_STRATEGY_SQUASH},
		},
	}
	c := &LocalClient{rpc: f}

	got, err := c.GetRepoFactory(t.Context(), "repo-1")
	if err != nil || got != f.resp {
		t.Fatalf("got=%v err=%v", got, err)
	}
	if f.req.GetRepoId() != "repo-1" {
		t.Fatalf("request repo_id=%q, want repo-1", f.req.GetRepoId())
	}

	f.err = connect.NewError(connect.CodeUnavailable, errors.New("daemon unavailable"))
	if got, err := c.GetRepoFactory(t.Context(), "repo-1"); got != nil || connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("got=%v err=%v", got, err)
	}
}
