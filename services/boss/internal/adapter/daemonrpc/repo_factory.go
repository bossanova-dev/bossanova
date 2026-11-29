package daemonrpc

import (
	"context"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func (c *LocalClient) GetRepoFactory(ctx context.Context, repoID string) (*pb.GetRepoFactoryResponse, error) {
	resp, err := c.rpc.GetRepoFactory(ctx, connect.NewRequest(&pb.GetRepoFactoryRequest{RepoId: repoID}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}
