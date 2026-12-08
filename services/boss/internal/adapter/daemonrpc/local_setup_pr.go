package daemonrpc

import (
	"context"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func (c *LocalClient) OpenSetupPR(ctx context.Context, repoID string, includePaths []string) (*pb.OpenSetupPRResponse, error) {
	resp, err := c.rpc.OpenSetupPR(ctx, connect.NewRequest(&pb.OpenSetupPRRequest{RepoId: repoID, IncludePaths: includePaths}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}
