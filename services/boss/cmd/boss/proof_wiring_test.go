package main

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/daemontest"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
)

type proofLinkWiringDaemon struct {
	bossanovav1connect.UnimplementedDaemonServiceHandler
	checkout string
	asked    *pb.GetProofPageLinkRequest
}

func (d *proofLinkWiringDaemon) ResolveContext(_ context.Context, req *connect.Request[pb.ResolveContextRequest]) (*connect.Response[pb.ResolveContextResponse], error) {
	if req.Msg.GetWorkingDirectory() != d.checkout {
		return connect.NewResponse(&pb.ResolveContextResponse{}), nil
	}
	return connect.NewResponse(&pb.ResolveContextResponse{Repo: &pb.Repo{Id: "repo-1"}}), nil
}

func (d *proofLinkWiringDaemon) GetProofPageLink(_ context.Context, req *connect.Request[pb.GetProofPageLinkRequest]) (*connect.Response[pb.GetProofPageLinkResponse], error) {
	d.asked = req.Msg
	return connect.NewResponse(&pb.GetProofPageLinkResponse{PageUrl: "https://app.example/review/acme/widgets/7?head=bbbb#k=daemon-key"}), nil
}

func TestProofOpenWiring_Sessions_AC279001(t *testing.T) {
	checkout := t.TempDir()
	daemon := &proofLinkWiringDaemon{checkout: checkout}
	socket := daemontest.Serve(t, daemon)
	out, status := executeBoss(t, socket, "proof", "open", "7", "--repo", checkout, "--print")
	if status != 0 || out != "https://app.example/review/acme/widgets/7?head=bbbb#k=daemon-key\n" {
		t.Fatalf("out=%q status=%d", out, status)
	}
	if daemon.asked.GetRepoId() != "repo-1" || daemon.asked.GetPrNumber() != 7 {
		t.Fatalf("daemon asked %v", daemon.asked)
	}
}
