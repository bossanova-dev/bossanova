package server

import (
	"context"
	"crypto/sha256"
	"errors"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type OrganizationRosterSigner interface {
	SignOrganizationEntry(context.Context, []byte) (orgroster.Record, error)
}

// OrganizationRosterTrust anchors an organization roster at a head the owner
// trusts, returning the anchored sequence number.
type OrganizationRosterTrust interface {
	TrustHead(ctx context.Context, organizationID string, head [32]byte) (uint64, error)
}

// TrustOrganizationRosterHead anchors this daemon's organization roster at a
// head the operator obtained out of band from an existing admin.
func (s *Server) TrustOrganizationRosterHead(ctx context.Context, req *connect.Request[pb.TrustOrganizationRosterHeadRequest]) (*connect.Response[pb.TrustOrganizationRosterHeadResponse], error) {
	id := req.Msg.GetOrganizationId()
	if id == "" || len(req.Msg.GetEntryHash()) != sha256.Size {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("organization id and full 32-byte roster entry hash required"))
	}
	if s.organizationRosterTrust == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("organization roster trust unavailable; this daemon is not connected to Bossanova Cloud"))
	}
	seq, err := s.organizationRosterTrust.TrustHead(ctx, id, [32]byte(req.Msg.GetEntryHash()))
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return connect.NewResponse(&pb.TrustOrganizationRosterHeadResponse{Seq: seq}), nil
}

func (s *Server) SignOrganizationRosterEntry(ctx context.Context, req *connect.Request[pb.SignOrganizationRosterEntryRequest]) (*connect.Response[pb.SignOrganizationRosterEntryResponse], error) {
	if _, err := orgroster.Decode(req.Msg.UnsignedEntry); err != nil {
		if errors.Is(err, orgroster.ErrUnknownEntryKind) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, err)
		}
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid organization roster entry"))
	}
	if s.rosterSigner == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("device roster signing unavailable"))
	}
	record, err := s.rosterSigner.SignOrganizationEntry(ctx, req.Msg.UnsignedEntry)
	if err != nil {
		return nil, deviceError(err)
	}
	return connect.NewResponse(&pb.SignOrganizationRosterEntryResponse{SignedEntry: record.Entry, Signature: record.Signature}), nil
}
