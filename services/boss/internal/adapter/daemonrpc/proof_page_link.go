package daemonrpc

import (
	"context"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// GetProofPageLink reads the keyed page URL of the newest hosted proof page
// this daemon published for a repository's pull request. NotFound means it
// published none.
func (c *LocalClient) GetProofPageLink(ctx context.Context, repoID string, prNumber int32) (*pb.GetProofPageLinkResponse, error) {
	resp, err := c.rpc.GetProofPageLink(ctx, connect.NewRequest(&pb.GetProofPageLinkRequest{RepoId: repoID, PrNumber: prNumber}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}
