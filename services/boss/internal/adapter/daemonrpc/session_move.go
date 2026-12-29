package daemonrpc

import (
	"context"

	"connectrpc.com/connect"

	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// CheckSessionMoves asks which sessions another of the person's computers could
// take.
func (c *LocalClient) CheckSessionMoves(ctx context.Context, req *pb.CheckSessionMovesRequest) (*pb.CheckSessionMovesResponse, error) {
	resp, err := c.rpc.CheckSessionMoves(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

// MoveSessionToComputer starts to move a session to another computer, and
// returns it as it leaves.
func (c *LocalClient) MoveSessionToComputer(ctx context.Context, sessionID, daemonID string) (*pb.Session, error) {
	resp, err := c.rpc.MoveSessionToComputer(ctx, connect.NewRequest(&pb.MoveSessionToComputerRequest{SessionId: sessionID, TargetDaemonId: daemonID}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetSession(), nil
}
