package cloudrpc

import (
	"context"

	"connectrpc.com/connect"

	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// MarkDraftReady takes the session's draft PR out of draft.
func (c *RemoteClient) MarkDraftReady(ctx context.Context, id string) error {
	if _, err := c.rpc.ProxyMarkDraftReady(ctx, connect.NewRequest(&pb.ProxyMarkDraftReadyRequest{Id: id})); err != nil {
		return rpcerror.WrapError(err)
	}
	return nil
}
