package daemonrpc

import (
	"context"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func (c *LocalClient) GetRepoSetup(ctx context.Context, repoID string) (*pb.GetRepoSetupResponse, error) {
	resp, err := c.rpc.GetRepoSetup(ctx, connect.NewRequest(&pb.GetRepoSetupRequest{RepoId: repoID}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}
