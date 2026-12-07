package daemonrpc

import (
	"context"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// OpenSealedBody asks the daemon to open a sealed body with the content keys it
// holds; the keys never leave the daemon.
func (c *LocalClient) OpenSealedBody(ctx context.Context, req *pb.OpenSealedBodyRequest) (*pb.OpenSealedBodyResponse, error) {
	response, err := c.rpc.OpenSealedBody(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}
