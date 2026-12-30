package socketbackend

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type proofLinkDaemon struct {
	bossanovav1connect.UnimplementedDaemonServiceHandler
	req *pb.GetProofPageLinkRequest
}

func (f *proofLinkDaemon) GetProofPageLink(_ context.Context, req *connect.Request[pb.GetProofPageLinkRequest]) (*connect.Response[pb.GetProofPageLinkResponse], error) {
	f.req = req.Msg
	if req.Msg.GetPrNumber() == 404 {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("this daemon has published no hosted review page for that pull request"))
	}
	return connect.NewResponse(&pb.GetProofPageLinkResponse{PageUrl: "https://app.example/review/acme/widgets/7?head=bbbb#k=key", HeadSha: "bbbb", PublishedAt: timestamppb.New(time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC))}), nil
}

func TestProofLink(t *testing.T) {
	t.Parallel()
	fake := &proofLinkDaemon{}
	backend, err := New(serveFakeDaemon(t, fake))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	resp, err := backend.GetProofPageLink(context.Background(), &pb.GetProofPageLinkRequest{RepoId: "repo-1", PrNumber: 7})
	if err != nil {
		t.Fatalf("GetProofPageLink: %v", err)
	}
	if fake.req.GetRepoId() != "repo-1" || fake.req.GetPrNumber() != 7 || resp.GetPageUrl() != "https://app.example/review/acme/widgets/7?head=bbbb#k=key" {
		t.Fatalf("request %v, response %v", fake.req, resp)
	}
	if _, err := backend.GetProofPageLink(context.Background(), &pb.GetProofPageLinkRequest{RepoId: "repo-1", PrNumber: 404}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("miss = %v, want NotFound", err)
	}
}
