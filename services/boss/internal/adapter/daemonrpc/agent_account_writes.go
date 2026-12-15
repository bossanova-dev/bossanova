package daemonrpc

import (
	"context"

	"connectrpc.com/connect"

	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/daemoncaps"
)

// The credential writes probe the daemon before sending a third-party upstream
// profile, which an older daemon would store as a Claude OAuth token.

func (c *LocalClient) AddAgentAccount(ctx context.Context, req *pb.AddAgentAccountRequest) (*pb.AgentAccount, error) {
	if err := daemoncaps.RequireForAgentAccountCredential(ctx, c.rpc, req.GetProvider(), req.GetCredential()); err != nil {
		return nil, rpcerror.WrapError(err)
	}
	resp, err := c.rpc.AddAgentAccount(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.Account, nil
}

func (c *LocalClient) RefreshAgentAccount(ctx context.Context, req *pb.RefreshAgentAccountRequest) (*pb.RefreshAgentAccountResponse, error) {
	if err := daemoncaps.RequireForAgentAccountCredential(ctx, c.rpc, "", req.GetCredential()); err != nil {
		return nil, rpcerror.WrapError(err)
	}
	resp, err := c.rpc.RefreshAgentAccount(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}
