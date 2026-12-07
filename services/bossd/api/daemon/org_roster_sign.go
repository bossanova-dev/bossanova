package server

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type OrganizationRosterSigner interface {
	SignOrganizationEntry(context.Context, []byte) (orgroster.Record, error)
}

func (s *Server) SignOrganizationRosterEntry(ctx context.Context, req *connect.Request[pb.SignOrganizationRosterEntryRequest]) (*connect.Response[pb.SignOrganizationRosterEntryResponse], error) {
	if _, err := orgroster.Decode(req.Msg.UnsignedEntry); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid organization roster entry"))
	}
	if s.organizationRosterSigner == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("device roster signing unavailable"))
	}
	record, err := s.organizationRosterSigner.SignOrganizationEntry(ctx, req.Msg.UnsignedEntry)
	if err != nil {
		return nil, deviceError(err)
	}
	return connect.NewResponse(&pb.SignOrganizationRosterEntryResponse{SignedEntry: record.Entry, Signature: record.Signature}), nil
}
