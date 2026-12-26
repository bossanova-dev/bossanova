package cloudrpc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
)

// targetDroppingServer answers cron writes as a server that predates the chat
// target does: the job comes back without one.
type targetDroppingServer struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler
	deleted []string
}

func (f *targetDroppingServer) ProxyCreateCronJob(context.Context, *connect.Request[pb.ProxyCreateCronJobRequest]) (*connect.Response[pb.ProxyCreateCronJobResponse], error) {
	return connect.NewResponse(&pb.ProxyCreateCronJobResponse{Job: &pb.CronJob{Id: "cj-new"}}), nil
}

func (f *targetDroppingServer) ProxyDeleteCronJob(_ context.Context, req *connect.Request[pb.ProxyDeleteCronJobRequest]) (*connect.Response[pb.ProxyDeleteCronJobResponse], error) {
	f.deleted = append(f.deleted, req.Msg.GetId())
	return connect.NewResponse(&pb.ProxyDeleteCronJobResponse{}), nil
}

// A job aimed at a chat must never be left behind as one that starts a new
// session on every fire.
func TestRemoteCreateCronJobTakesBackAJobThatLostItsChat(t *testing.T) {
	t.Parallel()
	fake := &targetDroppingServer{}
	path, handler := bossanovav1connect.NewOrchestratorServiceHandler(fake)
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := NewRemote(srv.URL, "tok", nil)
	readySealing{repos: []string{"repo-1"}}.install(c)

	_, err := c.CreateCronJobOn(context.Background(), "d-1", &pb.CreateCronJobRequest{
		RepoId: "repo-1", Name: "morning", Prompt: "go", Schedule: "0 8 * * *", TargetChatId: "chat-1",
	})

	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("err = %v, want Unimplemented", err)
	}
	if len(fake.deleted) != 1 || fake.deleted[0] != "cj-new" {
		t.Fatalf("deleted = %v, want the job just created", fake.deleted)
	}
}
