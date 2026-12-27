package server

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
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
	ApproveLocalJoin(context.Context, string, string) error
	DenyJoin(context.Context, string) error
	SignRevoke(context.Context, string) error
	TrustReset(context.Context, string) (core.Reset, error)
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
	out := &pb.ListRosterDevicesResponse{OwnDeviceId: v.OwnID, OwnFingerprint: v.OwnFingerprint, MembershipStatus: v.Status.State, HasRecoveryKey: v.HasRecoveryKey, RecoveryPublicKey: v.RecoveryPublicKey}
	if w := v.ApprovalWait; w.State != "" {
		out.ApprovalWait = &pb.DeviceApprovalWait{State: string(w.State), RequestId: w.RequestID, Code: w.Code, ExpiresAt: timestampOrNil(w.ExpiresAt), Message: w.Message()}
	}
	if v.Status.HasHead {
		out.HeadSeq = v.Status.Head.Seq
		out.HeadHash = v.Status.Head.Hash[:]
	}
	if reset := v.Status.PendingReset; reset != nil {
		out.PendingResetAt = timestamppb.New(reset.CreatedTime())
		out.PendingResetSeq = reset.Seq
		out.PendingResetFingerprint = reset.Fingerprint
		out.PendingResetDeviceKind = string(reset.DeviceKind)
	}
	for _, d := range v.Devices {
		fp, e := core.Fingerprint(d.Device.SigningPub, d.Device.SealingPub)
		if e != nil {
			return nil, deviceError(e)
		}
		row := &pb.RosterDevice{DeviceId: d.Device.ID, Kind: string(d.Device.Kind), Label: d.Device.Label, Fingerprint: fp, IsActive: d.Device.Active, IsPending: d.Device.Pending}
		row.AddedAt = timestampOrNil(d.AddedAt)
		row.RevokedAt = timestampOrNil(d.RevokedAt)
		out.Devices = append(out.Devices, row)
	}
	return connect.NewResponse(out), nil
}
func localDeviceJoin(v deviceroster.JoinRequest) *pb.LocalDeviceJoinRequest {
	out := &pb.LocalDeviceJoinRequest{
		Id:                   v.ID,
		RequesterPayload:     v.Payload,
		State:                v.State,
		ExpiresAt:            timestamppb.New(v.ExpiresAt),
		Code:                 v.Code,
		RequesterDisplayName: v.RequesterDisplayName,
		RequesterEmail:       v.RequesterEmail,
		RequesterDeviceLabel: v.RequesterDeviceLabel,
		IsOtherUser:          v.IsOtherUser,
		OrganizationName:     v.OrganizationName,
	}
	if v.RequesterLocation != nil {
		out.RequesterLocation = &pb.ApproximateLocation{
			City:             v.RequesterLocation.City,
			Region:           v.RequesterLocation.Region,
			CountryCode:      v.RequesterLocation.CountryCode,
			LatitudeDegrees:  v.RequesterLocation.LatitudeDegrees,
			LongitudeDegrees: v.RequesterLocation.LongitudeDegrees,
			NetworkPrefix:    v.RequesterLocation.NetworkPrefix,
		}
	}
	return out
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

// ApproveLocalDeviceJoin admits a device app on this machine without a
// comparison code; the roster service refuses unless this daemon is trusted.
func (s *Server) ApproveLocalDeviceJoin(ctx context.Context, req *connect.Request[pb.ApproveLocalDeviceJoinRequest]) (*connect.Response[pb.ApproveLocalDeviceJoinResponse], error) {
	svc := s.rosterDevices
	e := s.requireRoster()
	if e != nil {
		return nil, e
	}
	if e = svc.ApproveLocalJoin(ctx, req.Msg.Id, req.Msg.RequesterPayload); e != nil {
		return nil, deviceError(e)
	}
	return connect.NewResponse(&pb.ApproveLocalDeviceJoinResponse{}), nil
}
func (s *Server) DenyDeviceJoinRequest(ctx context.Context, req *connect.Request[pb.DenyDeviceJoinRequestRequest]) (*connect.Response[pb.DenyDeviceJoinRequestResponse], error) {
	svc := s.rosterDevices
	e := s.requireRoster()
	if e != nil {
		return nil, e
	}
	if e = svc.DenyJoin(ctx, req.Msg.Id); e != nil {
		return nil, deviceError(e)
	}
	return connect.NewResponse(&pb.DenyDeviceJoinRequestResponse{}), nil
}
func (s *Server) RevokeRosterDevice(ctx context.Context, req *connect.Request[pb.RevokeRosterDeviceRequest]) (*connect.Response[pb.RevokeRosterDeviceResponse], error) {
	svc := s.rosterDevices
	e := s.requireRoster()
	if e != nil {
		return nil, e
	}
	details, e := svc.Devices(ctx)
	if e != nil {
		return nil, deviceError(e)
	}
	for _, target := range details.Devices {
		if target.Device.ID != req.Msg.DeviceId {
			continue
		}
		if target.Device.Active {
			if e = svc.SignRevoke(ctx, req.Msg.DeviceId); e != nil {
				return nil, deviceError(e)
			}
		}
		if target.Device.Kind == core.DeviceKindDaemon {
			e = s.revokeRosterCredentialRegistry(ctx, target.Device.CloudID)
			if e != nil {
				return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("device %s is revoked on the roster, but its legacy credential registry revocation failed; nonmember daemons may still share credentials with it; retry boss devices revoke %s: %w", req.Msg.DeviceId, req.Msg.DeviceId, e))
			}
		}
		return connect.NewResponse(&pb.RevokeRosterDeviceResponse{}), nil
	}
	return nil, connect.NewError(connect.CodeNotFound, errors.New("device not found on roster"))
}

func (s *Server) revokeRosterCredentialRegistry(ctx context.Context, daemonID string) error {
	if s.credentialDevices == nil {
		return errors.New("credential device enrollment is not configured")
	}
	err := s.credentialDevices.revokeRegistry(ctx, daemonID)
	if err == nil {
		return nil
	}
	if connect.CodeOf(err) != connect.CodeNotFound && connect.CodeOf(err) != connect.CodeFailedPrecondition {
		return err
	}
	devices, listErr := s.credentialDevices.list(ctx)
	if listErr != nil {
		return fmt.Errorf("confirm credential registry revocation: %w", listErr)
	}
	for _, device := range devices {
		if device.DaemonId == daemonID && device.Status != "revoked" {
			return err
		}
	}
	return nil
}

// TrustRosterReset re-pins this daemon's roster at a pending reset once the
// user typed the new device's fingerprint.
func (s *Server) TrustRosterReset(ctx context.Context, req *connect.Request[pb.TrustRosterResetRequest]) (*connect.Response[pb.TrustRosterResetResponse], error) {
	if e := s.requireRoster(); e != nil {
		return nil, e
	}
	if req.Msg.GetFingerprint() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("--fingerprint is required"))
	}
	reset, err := s.rosterDevices.TrustReset(ctx, req.Msg.GetFingerprint())
	switch {
	case errors.Is(err, deviceroster.ErrNoPendingReset), errors.Is(err, deviceroster.ErrResetFingerprintMismatch):
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	case err != nil:
		return nil, deviceError(err)
	}
	return connect.NewResponse(&pb.TrustRosterResetResponse{ResetAt: timestamppb.New(reset.CreatedTime()), HeadSeq: reset.Seq}), nil
}

func deviceError(err error) error {
	if errors.Is(err, deviceroster.ErrJoin) || errors.Is(err, deviceroster.ErrNotMember) || errors.Is(err, core.ErrInvalidEntry) || errors.Is(err, core.ErrUnknownEntryKind) || errors.Is(err, orgroster.ErrUnknownEntryKind) {
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return err
}

func (s *Server) refuseLegacyApproval(ctx context.Context) error {
	if s.rosterDevices == nil {
		return nil
	}
	details, err := s.rosterDevices.Devices(ctx)
	if err != nil {
		return deviceError(err)
	}
	if details.Status.State == deviceroster.Member {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("this daemon is a device-roster member; use boss devices approve"))
	}
	if details.Status.State == deviceroster.Unverified {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("device roster is not verified; use boss devices approve after reconnecting"))
	}
	if details.Status.State == deviceroster.ResetPending {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("this account's devices were reset; run boss devices list and trust the reset first"))
	}
	return nil
}
