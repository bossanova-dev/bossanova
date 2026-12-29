package daemonrpc

import (
	"context"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// GetMergeOrder returns the order a repository's ready pull requests should
// merge in, or the run working through one.
func (c *LocalClient) GetMergeOrder(ctx context.Context, repoID string) (*pb.GetMergeOrderResponse, error) {
	resp, err := c.rpc.GetMergeOrder(ctx, connect.NewRequest(&pb.GetMergeOrderRequest{RepoId: repoID}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

// RunMergeOrder starts or stops a merge run, and returns it.
func (c *LocalClient) RunMergeOrder(ctx context.Context, req *pb.RunMergeOrderRequest) (*pb.MergeOrder, error) {
	resp, err := c.rpc.RunMergeOrder(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetOrder(), nil
}
