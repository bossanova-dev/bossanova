package daemonrpc

import (
	"context"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func (c *LocalClient) ApplySetupCheck(ctx context.Context, req *pb.ApplySetupCheckRequest) (*pb.ApplySetupCheckResponse, error) {
	resp, err := c.rpc.ApplySetupCheck(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}
