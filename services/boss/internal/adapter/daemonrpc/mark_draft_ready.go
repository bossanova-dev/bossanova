package daemonrpc

import (
	"context"

	"connectrpc.com/connect"

	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// MarkDraftReady takes the session's draft PR out of draft.
func (c *LocalClient) MarkDraftReady(ctx context.Context, sessionID string) error {
	if _, err := c.rpc.MarkDraftReady(ctx, connect.NewRequest(&pb.MarkDraftReadyRequest{SessionId: sessionID})); err != nil {
		return rpcerror.WrapError(err)
	}
	return nil
}
