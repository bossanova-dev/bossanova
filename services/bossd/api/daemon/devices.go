package server

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/deviceroster"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type RosterDevices interface {
	Devices(context.Context) (deviceroster.RosterDetails, error)
	ListJoins(context.Context) ([]deviceroster.JoinRequest, error)
	RequestJoin(context.Context, string) (deviceroster.JoinRequest, error)
	JoinStatus(context.Context, string) (deviceroster.JoinRequest, error)
	BeginJoin(context.Context, string) (string, error)
	ConfirmJoin(context.Context, string, string) error
	SignRevoke(context.Context, string) error
}

func (s *Server) requireRoster() error {
	if s.rosterDevices == nil {
		return connect.NewError(connect.CodeUnavailable, errors.New("device roster unavailable; connect to Bossanova Cloud"))
	}
	return nil
}
func (s *Server) ListRosterDevices(ctx context.Context, _ *connect.Request[pb.ListRosterDevicesRequest]) (*connect.Response[pb.ListRosterDevicesResponse], error) {
	svc := s.rosterDevices
	e := s.requireRoster()
	if e != nil {
		return nil, e
	}
	v, e := svc.Devices(ctx)
	if e != nil {
		return nil, deviceError(e)
	}
	out := &pb.ListRosterDevicesResponse{OwnDeviceId: v.OwnID, MembershipStatus: v.Status.State, HasRecoveryKey: v.HasRecoveryKey}
	if v.Status.HasHead {
		out.HeadSeq = v.Status.Head.Seq
		out.HeadHash = v.Status.Head.Hash[:]
	}
	for _, d := range v.Devices {
		fp, e := core.Fingerprint(d.Device.SigningPub, d.Device.SealingPub)
		if e != nil {
			return nil, deviceError(e)
		}
		row := &pb.RosterDevice{DeviceId: d.Device.ID, Kind: string(d.Device.Kind), Label: d.Device.Label, Fingerprint: fp, IsActive: d.Device.Active}
		row.AddedAt = timestampOrNil(d.AddedAt)
		row.RevokedAt = timestampOrNil(d.RevokedAt)
		out.Devices = append(out.Devices, row)
	}
	return connect.NewResponse(out), nil
}
func localDeviceJoin(v deviceroster.JoinRequest) *pb.LocalDeviceJoinRequest {
	return &pb.LocalDeviceJoinRequest{Id: v.ID, RequesterPayload: v.Payload, State: v.State, ExpiresAt: timestamppb.New(v.ExpiresAt), Code: v.Code}
}
func (s *Server) ListDeviceJoinRequests(ctx context.Context, _ *connect.Request[pb.ListLocalDeviceJoinRequestsRequest]) (*connect.Response[pb.ListLocalDeviceJoinRequestsResponse], error) {
	svc := s.rosterDevices
	e := s.requireRoster()
	if e != nil {
		return nil, e
	}
	v, e := svc.ListJoins(ctx)
	if e != nil {
		return nil, deviceError(e)
	}
	out := &pb.ListLocalDeviceJoinRequestsResponse{}
	for _, j := range v {
		out.JoinRequests = append(out.JoinRequests, localDeviceJoin(j))
	}
	return connect.NewResponse(out), nil
}
func (s *Server) RequestDeviceJoin(ctx context.Context, req *connect.Request[pb.RequestDeviceJoinRequest]) (*connect.Response[pb.RequestDeviceJoinResponse], error) {
	svc := s.rosterDevices
	e := s.requireRoster()
	if e != nil {
		return nil, e
	}
	v, e := svc.RequestJoin(ctx, req.Msg.Label)
	if e != nil {
		return nil, deviceError(e)
	}
	return connect.NewResponse(&pb.RequestDeviceJoinResponse{JoinRequest: localDeviceJoin(v)}), nil
}
func (s *Server) GetDeviceJoinRequest(ctx context.Context, req *connect.Request[pb.GetLocalDeviceJoinRequestRequest]) (*connect.Response[pb.GetLocalDeviceJoinRequestResponse], error) {
	svc := s.rosterDevices
	e := s.requireRoster()
	if e != nil {
		return nil, e
	}
	v, e := svc.JoinStatus(ctx, req.Msg.Id)
	if e != nil {
		return nil, deviceError(e)
	}
	return connect.NewResponse(&pb.GetLocalDeviceJoinRequestResponse{JoinRequest: localDeviceJoin(v)}), nil
}
func (s *Server) BeginDeviceJoinApproval(ctx context.Context, req *connect.Request[pb.BeginDeviceJoinApprovalRequest]) (*connect.Response[pb.BeginDeviceJoinApprovalResponse], error) {
	svc := s.rosterDevices
	e := s.requireRoster()
	if e != nil {
		return nil, e
	}
	v, e := svc.BeginJoin(ctx, req.Msg.Id)
	if e != nil {
		return nil, deviceError(e)
	}
	return connect.NewResponse(&pb.BeginDeviceJoinApprovalResponse{Code: v}), nil
}
func (s *Server) ConfirmDeviceJoinApproval(ctx context.Context, req *connect.Request[pb.ConfirmDeviceJoinApprovalRequest]) (*connect.Response[pb.ConfirmDeviceJoinApprovalResponse], error) {
	svc := s.rosterDevices
	e := s.requireRoster()
	if e != nil {
		return nil, e
	}
	if e = svc.ConfirmJoin(ctx, req.Msg.Id, req.Msg.ScannedPayload); e != nil {
		return nil, deviceError(e)
	}
	return connect.NewResponse(&pb.ConfirmDeviceJoinApprovalResponse{}), nil
}
func (s *Server) RevokeRosterDevice(ctx context.Context, req *connect.Request[pb.RevokeRosterDeviceRequest]) (*connect.Response[pb.RevokeRosterDeviceResponse], error) {
	svc := s.rosterDevices
	e := s.requireRoster()
	if e != nil {
		return nil, e
	}
	if e = svc.SignRevoke(ctx, req.Msg.DeviceId); e != nil {
		return nil, deviceError(e)
	}
	return connect.NewResponse(&pb.RevokeRosterDeviceResponse{}), nil
}
func deviceError(err error) error {
	if errors.Is(err, deviceroster.ErrJoin) || errors.Is(err, deviceroster.ErrNotMember) || errors.Is(err, core.ErrInvalidEntry) {
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return err
}
