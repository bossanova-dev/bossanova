package daemonrpc

import (
	"context"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// SignCloudRequest keeps the daemon's private signing key behind its socket API.
func (c *LocalClient) SignCloudRequest(ctx context.Context, req *pb.SignCloudRequestRequest) (*pb.SignCloudRequestResponse, error) {
	response, err := c.rpc.SignCloudRequest(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}
