package daemonrpc

import (
	"context"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func (c *LocalClient) SignViewerCommand(ctx context.Context, req *pb.SignViewerCommandRequest) (*pb.SignViewerCommandResponse, error) {
	response, err := c.rpc.SignViewerCommand(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}
