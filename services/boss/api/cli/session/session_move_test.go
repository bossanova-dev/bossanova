package session

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/recurser/boss/internal/domain/rpc"
	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/recurser/bossalib/contract/cloud/freetier"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type moveClient struct {
	Client
	refusal, target string
	end             *pb.Session
}

func (c *moveClient) CheckSessionMoves(_ context.Context, req *pb.CheckSessionMovesRequest) (*pb.CheckSessionMovesResponse, error) {
	return &pb.CheckSessionMovesResponse{Checks: []*pb.SessionMoveCheck{{SessionId: req.GetSessionIds()[0], Refusal: c.refusal}}}, nil
}

func (c *moveClient) MoveSessionToComputer(_ context.Context, id, target string) (*pb.Session, error) {
	c.target = target
	return &pb.Session{Id: id}, nil
}

func (c *moveClient) GetSession(context.Context, string, rpc.SessionReadOptions) (*pb.Session, error) {
	if c.end == nil {
		return nil, rpcerr.New(rpcerr.NotFound, errors.New("session not found"))
	}
	return c.end, nil
}

func TestMoveNamesTheComputerAndSaysHowItEnded_Sessions_AC561005(t *testing.T) {
	c := &moveClient{}
	g := New(func(*cobra.Command) (Client, error) { return c, nil }, Options{ListComputers: func(*cobra.Command) (freetier.MachineList, error) {
		return freetier.MachineList{Machines: []freetier.Machine{{ID: "daemon-1", Name: "build-box"}}}, nil
	}})
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		cmd := g.sessionMoveCmd()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{strings.Repeat("a", 32)}, args...))
		err := cmd.ExecuteContext(t.Context())
		return out.String(), err
	}
	if out, err := run("--to", "Build-Box"); err != nil || c.target != "daemon-1" || !strings.Contains(out, "The session is on build-box now.") {
		t.Fatalf("move: %q, %v, target %q", out, err, c.target)
	}
	c.end = &pb.Session{Move: &pb.SessionMove{State: pb.SessionMoveState_SESSION_MOVE_STATE_FAILED, Error: "It needs Xcode."}}
	if _, err := run("--to", "build-box"); err == nil || !strings.Contains(err.Error(), "the session stays here: It needs Xcode.") {
		t.Fatalf("failed move: %v", err)
	}
	c.refusal = "It waits for your answer."
	if out, err := run("--to", "build-box", "--check"); err != nil || !strings.Contains(out, "can't move to build-box. It waits for your answer.") {
		t.Fatalf("check: %q, %v", out, err)
	}
}
