package daemonrpc

import (
	"context"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// MoveRepo re-points a repo at the checkout of the same origin at localPath.
func (c *LocalClient) MoveRepo(ctx context.Context, id, localPath string) (*pb.MoveRepoResponse, error) {
	resp, err := c.rpc.MoveRepo(ctx, connect.NewRequest(&pb.MoveRepoRequest{Id: id, LocalPath: localPath}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}
