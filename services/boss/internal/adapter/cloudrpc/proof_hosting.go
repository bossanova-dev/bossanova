package cloudrpc

import (
	"context"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// GetOrganizationProofHosting reads an organization's hosted proof pages
// setting, link sharing included.
func (c *RemoteClient) GetOrganizationProofHosting(ctx context.Context, organizationID string) (*pb.OrganizationProofHosting, error) {
	resp, err := c.rpc.GetOrganizationProofHosting(ctx, connect.NewRequest(&pb.GetOrganizationProofHostingRequest{OrganizationId: organizationID}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetProofHosting(), nil
}

// SetOrganizationProofHosting turns an organization's hosted proof pages on
// or off and leaves link sharing unchanged. bosso refuses a non-owner.
func (c *RemoteClient) SetOrganizationProofHosting(ctx context.Context, organizationID string, isEnabled bool) (*pb.OrganizationProofHosting, error) {
	resp, err := c.rpc.SetOrganizationProofHosting(ctx, connect.NewRequest(&pb.SetOrganizationProofHostingRequest{OrganizationId: organizationID, IsEnabled: isEnabled}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetProofHosting(), nil
}
