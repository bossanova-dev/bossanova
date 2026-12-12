package socketbackend

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func (f *fakeDaemon) MoveRepo(_ context.Context, req *connect.Request[pb.MoveRepoRequest]) (*connect.Response[pb.MoveRepoResponse], error) {
	f.moveRepoReq = req.Msg
	return connect.NewResponse(&pb.MoveRepoResponse{
		Repo:                  &pb.Repo{Id: req.Msg.GetId(), LocalPath: req.Msg.GetLocalPath()},
		PreviousLocalPath:     "/old/widget",
		RepairedWorktreePaths: []string{"/wt/one"},
	}), nil
}

func TestMoveRepoRoundTrips(t *testing.T) {
	t.Parallel()
	fake := &fakeDaemon{}
	backend, err := New(serveFakeDaemon(t, fake))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	got, err := backend.MoveRepo(context.Background(), "repo-1", "/new/widget")
	if err != nil {
		t.Fatalf("MoveRepo: %v", err)
	}
	if fake.moveRepoReq.GetId() != "repo-1" || fake.moveRepoReq.GetLocalPath() != "/new/widget" {
		t.Fatalf("request not forwarded: %+v", fake.moveRepoReq)
	}
	if got.GetRepo().GetLocalPath() != "/new/widget" || got.GetPreviousLocalPath() != "/old/widget" || len(got.GetRepairedWorktreePaths()) != 1 {
		t.Fatalf("unexpected response: %+v", got)
	}
}
