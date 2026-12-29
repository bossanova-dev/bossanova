package upstream

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/deviceroster"
)

type DeviceJoinRemote struct{ Roster *DeviceRosterRemote }

func (r *DeviceJoinRemote) Create(ctx context.Context, payload string) (deviceroster.JoinRequest, error) {
	q := connect.NewRequest(&pb.CreateDaemonDeviceJoinRequestRequest{RequesterPayload: []byte(payload)})
	q.Header().Set("Authorization", "Bearer "+r.Roster.Token())
	res, e := r.Roster.Client.CreateDaemonDeviceJoinRequest(ctx, q)
	if e != nil {
		return deviceroster.JoinRequest{}, e
	}
	return localJoin(res.Msg.JoinRequest)
}
func (r *DeviceJoinRemote) List(ctx context.Context) ([]deviceroster.JoinRequest, error) {
	q := connect.NewRequest(&pb.ListDaemonDeviceJoinRequestsRequest{})
	q.Header().Set("Authorization", "Bearer "+r.Roster.Token())
	res, e := r.Roster.Client.ListDaemonDeviceJoinRequests(ctx, q)
	if e != nil {
		return nil, e
	}
	out := make([]deviceroster.JoinRequest, 0, len(res.Msg.JoinRequests))
	for _, v := range res.Msg.JoinRequests {
		j, e := localJoin(v)
		if e != nil {
			return nil, e
		}
		out = append(out, j)
	}
	return out, nil
}
func (r *DeviceJoinRemote) Get(ctx context.Context, id string) (deviceroster.JoinRequest, error) {
	q := connect.NewRequest(&pb.GetDaemonDeviceJoinRequestRequest{Id: id})
	q.Header().Set("Authorization", "Bearer "+r.Roster.Token())
	res, e := r.Roster.Client.GetDaemonDeviceJoinRequest(ctx, q)
	if e != nil {
		return deviceroster.JoinRequest{}, e
	}
	return localJoin(res.Msg.JoinRequest)
}
func (r *DeviceJoinRemote) Respond(ctx context.Context, id string, step deviceroster.JoinStep) (deviceroster.JoinRequest, error) {
	msg := &pb.RespondDaemonDeviceJoinRequestRequest{Id: id}
	switch step.Kind {
	case "commit":
		msg.Step = &pb.RespondDaemonDeviceJoinRequestRequest_ApproverCommit{ApproverCommit: &pb.DeviceJoinApproverCommit{ApproverCommit: step.Value, ApproverSigningPublicKey: step.SigningPub}}
	case "requester":
		msg.Step = &pb.RespondDaemonDeviceJoinRequestRequest_RequesterNonce{RequesterNonce: &pb.DeviceJoinRequesterNonce{RequesterNonce: step.Value}}
	case "approver":
		msg.Step = &pb.RespondDaemonDeviceJoinRequestRequest_ApproverNonce{ApproverNonce: &pb.DeviceJoinApproverNonce{ApproverNonce: step.Value}}
	case "owner_approval":
		msg.Step = &pb.RespondDaemonDeviceJoinRequestRequest_OwnerApproval{OwnerApproval: &pb.DeviceJoinOwnerApproval{Signature: step.Value, ApproverDeviceId: step.DeviceID}}
	case "deny":
		msg.Step = &pb.RespondDaemonDeviceJoinRequestRequest_Deny{Deny: &pb.DeviceJoinDenial{}}
	default:
		return deviceroster.JoinRequest{}, errors.New("unknown device join step")
	}
	q := connect.NewRequest(msg)
	q.Header().Set("Authorization", "Bearer "+r.Roster.Token())
	res, e := r.Roster.Client.RespondDaemonDeviceJoinRequest(ctx, q)
	if e != nil {
		return deviceroster.JoinRequest{}, e
	}
	return localJoin(res.Msg.JoinRequest)
}
func (r *DeviceJoinRemote) Complete(ctx context.Context, id string, isLetInBySignIn bool) (deviceroster.JoinRequest, error) {
	q := connect.NewRequest(&pb.CompleteDaemonDeviceJoinRequestRequest{Id: id, IsLetInBySignIn: isLetInBySignIn})
	q.Header().Set("Authorization", "Bearer "+r.Roster.Token())
	res, e := r.Roster.Client.CompleteDaemonDeviceJoinRequest(ctx, q)
	if e != nil {
		return deviceroster.JoinRequest{}, e
	}
	return localJoin(res.Msg.JoinRequest)
}
func localJoin(v *pb.DeviceJoinRequest) (deviceroster.JoinRequest, error) {
	if v == nil {
		return deviceroster.JoinRequest{}, errors.New("missing device join request")
	}
	state := map[pb.DeviceJoinRequestState]string{pb.DeviceJoinRequestState_DEVICE_JOIN_REQUEST_STATE_PENDING: "pending", pb.DeviceJoinRequestState_DEVICE_JOIN_REQUEST_STATE_COMMITTED: "committed", pb.DeviceJoinRequestState_DEVICE_JOIN_REQUEST_STATE_REVEALED: "revealed", pb.DeviceJoinRequestState_DEVICE_JOIN_REQUEST_STATE_COMPLETED: "completed", pb.DeviceJoinRequestState_DEVICE_JOIN_REQUEST_STATE_EXPIRED: "expired", pb.DeviceJoinRequestState_DEVICE_JOIN_REQUEST_STATE_CANCELED: "canceled"}[v.State]
	if state == "" || v.ExpiresAt == nil || v.ExpiresAt.CheckValid() != nil {
		return deviceroster.JoinRequest{}, errors.New("invalid device join metadata")
	}
	var loc *deviceroster.ApproximateLocation
	if v.RequesterLocation != nil {
		loc = &deviceroster.ApproximateLocation{
			City:             v.RequesterLocation.City,
			Region:           v.RequesterLocation.Region,
			CountryCode:      v.RequesterLocation.CountryCode,
			LatitudeDegrees:  v.RequesterLocation.LatitudeDegrees,
			LongitudeDegrees: v.RequesterLocation.LongitudeDegrees,
			NetworkPrefix:    v.RequesterLocation.NetworkPrefix,
		}
	}
	out := deviceroster.JoinRequest{
		ID:                     v.Id,
		Payload:                string(v.RequesterPayload),
		DaemonID:               v.RequesterDaemonId,
		RequesterUserID:        v.RequesterUserId,
		RequesterDisplayName:   v.RequesterDisplayName,
		RequesterEmail:         v.RequesterEmail,
		RequesterDeviceLabel:   v.RequesterDeviceLabel,
		RequesterDeviceKind:    v.RequesterDeviceKind,
		RequesterLocation:      loc,
		IsOtherUser:            v.IsOtherUser,
		IsSignedIn:             v.IsSignedIn,
		OrganizationID:         v.OrganizationId,
		OrganizationName:       v.OrganizationName,
		OwnerApprovalSignature: v.OwnerApprovalSignature,
		OwnerApproverDeviceID:  v.OwnerApproverDeviceId,
		OwnerApproverUserID:    v.OwnerApproverUserId,
		State:                  state,
		Commit:                 v.ApproverCommit,
		ApproverSigningPub:     v.ApproverSigningPublicKey,
		RequesterNonce:         v.RequesterNonce,
		ApproverNonce:          v.ApproverNonce,
		ExpiresAt:              v.ExpiresAt.AsTime(),
	}
	return out, nil
}
