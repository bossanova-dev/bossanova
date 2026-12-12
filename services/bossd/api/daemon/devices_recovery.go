package server

import (
	"context"
	"crypto/ed25519"
	"errors"

	"connectrpc.com/connect"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type RosterRecovery interface {
	SetRecoveryKey(context.Context, ed25519.PublicKey) error
	PrepareRecoveryAdd(context.Context, string) ([]byte, error)
	SubmitRecoveryAdd(context.Context, core.Record) error
}

func (s *Server) SetRecoveryKey(ctx context.Context, req *connect.Request[pb.SetRecoveryKeyRequest]) (*connect.Response[pb.SetRecoveryKeyResponse], error) {
	if err := s.requireRoster(); err != nil {
		return nil, err
	}
	rec, ok := s.rosterDevices.(RosterRecovery)
	if !ok {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("device roster recovery unavailable"))
	}
	if len(req.Msg.PublicKey) != ed25519.PublicKeySize {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("recovery public key must be 32 bytes"))
	}
	if err := rec.SetRecoveryKey(ctx, req.Msg.PublicKey); err != nil {
		return nil, recoveryError(err)
	}
	return connect.NewResponse(&pb.SetRecoveryKeyResponse{}), nil
}
func (s *Server) PrepareRecoveryAdd(ctx context.Context, req *connect.Request[pb.PrepareRecoveryAddRequest]) (*connect.Response[pb.PrepareRecoveryAddResponse], error) {
	if err := s.requireRoster(); err != nil {
		return nil, err
	}
	rec, ok := s.rosterDevices.(RosterRecovery)
	if !ok {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("device roster recovery unavailable"))
	}
	raw, err := rec.PrepareRecoveryAdd(ctx, req.Msg.Label)
	if err != nil {
		return nil, recoveryError(err)
	}
	return connect.NewResponse(&pb.PrepareRecoveryAddResponse{Entry: raw}), nil
}
func (s *Server) SubmitRecoveryAdd(ctx context.Context, req *connect.Request[pb.SubmitRecoveryAddRequest]) (*connect.Response[pb.SubmitRecoveryAddResponse], error) {
	if err := s.requireRoster(); err != nil {
		return nil, err
	}
	rec, ok := s.rosterDevices.(RosterRecovery)
	if !ok {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("device roster recovery unavailable"))
	}
	if err := rec.SubmitRecoveryAdd(ctx, core.Record{Entry: req.Msg.Entry, Signature: req.Msg.Signature}); err != nil {
		return nil, recoveryError(err)
	}
	return connect.NewResponse(&pb.SubmitRecoveryAddResponse{}), nil
}
func recoveryError(err error) error {
	return connect.NewError(connect.CodeFailedPrecondition, err)
}
