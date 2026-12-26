package cloudrpc

import (
	"context"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// RemoveDaemon removes a machine from the caller's account. The server revokes
// its token and refuses it until someone logs in on it again.
func (c *RemoteClient) RemoveDaemon(ctx context.Context, daemonID string) error {
	_, err := c.rpc.RemoveDaemon(ctx, connect.NewRequest(&pb.RemoveDaemonRequest{DaemonId: daemonID}))
	return rpcerror.WrapError(err)
}
