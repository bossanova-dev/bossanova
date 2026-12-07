package cloudrpc

import (
	"context"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func (c *RemoteClient) ListOrganizationRosterEntries(ctx context.Context, id string) (*pb.ListOrganizationRosterEntriesResponse, error) {
	response, err := c.rpc.ListOrganizationRosterEntries(ctx, connect.NewRequest(&pb.ListOrganizationRosterEntriesRequest{OrganizationId: id}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return response.Msg, nil
}
func (c *RemoteClient) ListOrganizationMemberRosters(ctx context.Context, id string) (*pb.ListOrganizationMemberRostersResponse, error) {
	response, err := c.rpc.ListOrganizationMemberRosters(ctx, connect.NewRequest(&pb.ListOrganizationMemberRostersRequest{OrganizationId: id}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return response.Msg, nil
}
func (c *RemoteClient) AppendOrganizationRosterEntry(ctx context.Context, r *pb.AppendOrganizationRosterEntryRequest) error {
	_, err := c.rpc.AppendOrganizationRosterEntry(ctx, connect.NewRequest(r))
	return rpcerror.WrapError(err)
}
