package daemonrpc

import (
	"context"

	"connectrpc.com/connect"

	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// ListAddableAgents returns the agents of the public registry as this machine
// stands with them.
func (c *LocalClient) ListAddableAgents(ctx context.Context) ([]*pb.AddableAgent, error) {
	resp, err := c.rpc.ListAddableAgents(ctx, connect.NewRequest(&pb.ListAddableAgentsRequest{}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetAgents(), nil
}

// SaveAgent adds an agent or gives one a variable.
func (c *LocalClient) SaveAgent(ctx context.Context, req *pb.SaveAgentRequest) (*pb.SaveAgentResponse, error) {
	resp, err := c.rpc.SaveAgent(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

// RemoveAgent takes an added agent away.
func (c *LocalClient) RemoveAgent(ctx context.Context, name string) error {
	_, err := c.rpc.RemoveAgent(ctx, connect.NewRequest(&pb.RemoveAgentRequest{Name: name}))
	return rpcerror.WrapError(err)
}
