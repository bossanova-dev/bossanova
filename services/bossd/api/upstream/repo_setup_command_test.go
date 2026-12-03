package upstream

import (
	"context"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/proto"
)

type repoSetupCommandServer struct {
	SessionCommandServer
	repoID   string
	response *pb.GetRepoSetupResponse
	err      error
}

func (s *repoSetupCommandServer) GetRepoSetup(_ context.Context, req *connect.Request[pb.GetRepoSetupRequest]) (*connect.Response[pb.GetRepoSetupResponse], error) {
	s.repoID = req.Msg.GetRepoId()
	if s.err != nil {
		return nil, s.err
	}
	return connect.NewResponse(s.response), nil
}

func TestDispatchGetRepoSetup(t *testing.T) {
	want := &pb.GetRepoSetupResponse{Fields: []*pb.RepoSetupField{{Key: "tracker", Value: "linear", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_SKILLS_CONFIG}}}
	srv := &repoSetupCommandServer{response: want}
	c := newTestClient(StreamStores{})
	c.commandHandler = &CommandHandlerAdapter{Commands: srv}
	c.cloudControl = fixedCloudControl("read-only")
	c.targetObjects = &targetFixture{objects: map[targetKey]CommandTargetObject{{"repo", "repo-1"}: {RepoID: "repo-1", Name: "repo-1"}}}
	out := make(chan *pb.DaemonEvent, 1)
	cmd := &pb.OrchestratorCommand{CommandId: "setup-1", Cmd: &pb.OrchestratorCommand_GetRepoSetup{GetRepoSetup: &pb.GetRepoSetupCommand{RepoId: "repo-1"}}}
	if ev := c.dispatchCommand(t.Context(), cmd, out); ev != nil {
		t.Fatalf("expected async response, got %v", ev)
	}
	result := (<-out).GetResult()
	if !result.GetOk() || result.GetCommandId() != "setup-1" || !proto.Equal(result.GetGetRepoSetup(), want) || srv.repoID != "repo-1" {
		t.Fatalf("result=%v repoID=%q", result, srv.repoID)
	}
	srv.err = connect.NewError(connect.CodeNotFound, errors.New("unknown repo"))
	if ev := c.dispatchCommand(t.Context(), cmd, out); ev != nil {
		t.Fatalf("expected async error, got %v", ev)
	}
	if result := (<-out).GetResult(); result.GetOk() || result.GetErrorCode() != pb.CommandResult_ERROR_CODE_NOT_FOUND {
		t.Fatalf("result=%v, want NotFound", result)
	}
	c.commandHandler = &fakeCommandHandler{}
	if ev := c.dispatchCommand(t.Context(), cmd, out); !strings.Contains(ev.GetResult().GetError(), "not wired") {
		t.Fatalf("unwired response=%v", ev)
	}
}

func TestGetRepoSetupAdapterUnwired(t *testing.T) {
	a := &CommandHandlerAdapter{Commands: &fakeSessionCommandServer{}}
	if _, err := a.GetRepoSetup(t.Context(), "repo-1"); err == nil || !strings.Contains(err.Error(), "not wired") {
		t.Fatalf("error=%v, want not wired", err)
	}
}
