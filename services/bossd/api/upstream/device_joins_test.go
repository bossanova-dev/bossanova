package upstream

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossd/internal/deviceroster"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestLocalJoinMapsRequesterAndLocation(t *testing.T) {
	t.Parallel()
	exp := time.Date(2026, 12, 10, 12, 10, 0, 0, time.UTC)
	pbReq := &pb.DeviceJoinRequest{
		Id:                     "jr-local-map",
		RequesterPayload:       []byte("payload-bytes"),
		RequesterDaemonId:      "dmn-1",
		State:                  pb.DeviceJoinRequestState_DEVICE_JOIN_REQUEST_STATE_REVEALED,
		ExpiresAt:              timestamppb.New(exp),
		RequesterUserId:        "usr-alice",
		RequesterDisplayName:   "Alice Example",
		RequesterEmail:         "alice@example.com",
		RequesterDeviceLabel:   "Alice MacBook",
		RequesterDeviceKind:    "mac",
		IsOtherUser:            true,
		OrganizationId:         "org-team",
		OrganizationName:       "Team",
		OwnerApprovalSignature: []byte("sig"),
		OwnerApproverDeviceId:  "dev-owner",
		OwnerApproverUserId:    "usr-owner",
		RequesterLocation: &pb.ApproximateLocation{
			City:             "Tokyo",
			Region:           "Tokyo",
			CountryCode:      "JP",
			LatitudeDegrees:  35.7,
			LongitudeDegrees: 139.7,
			NetworkPrefix:    "203.0.113.0/24",
		},
	}

	got, err := localJoin(pbReq)
	if err != nil {
		t.Fatalf("localJoin: %v", err)
	}
	if got.ID != "jr-local-map" ||
		got.RequesterUserID != "usr-alice" ||
		got.RequesterDisplayName != "Alice Example" ||
		got.RequesterEmail != "alice@example.com" ||
		got.RequesterDeviceLabel != "Alice MacBook" ||
		got.RequesterDeviceKind != "mac" ||
		!got.IsOtherUser ||
		got.OrganizationID != "org-team" ||
		got.OrganizationName != "Team" ||
		got.OwnerApproverDeviceID != "dev-owner" ||
		got.OwnerApproverUserID != "usr-owner" ||
		string(got.OwnerApprovalSignature) != "sig" {
		t.Fatalf("unexpected mapped JoinRequest: %+v", got)
	}
	if got.RequesterLocation == nil ||
		got.RequesterLocation.City != "Tokyo" ||
		got.RequesterLocation.Region != "Tokyo" ||
		got.RequesterLocation.CountryCode != "JP" ||
		got.RequesterLocation.LatitudeDegrees != 35.7 ||
		got.RequesterLocation.LongitudeDegrees != 139.7 ||
		got.RequesterLocation.NetworkPrefix != "203.0.113.0/24" {
		t.Fatalf("unexpected RequesterLocation: %+v", got.RequesterLocation)
	}
}

type fakeJoinRespondClient struct {
	bossanovav1connect.OrchestratorServiceClient
	gotReq *pb.RespondDaemonDeviceJoinRequestRequest
}

func (f *fakeJoinRespondClient) RespondDaemonDeviceJoinRequest(
	_ context.Context,
	req *connect.Request[pb.RespondDaemonDeviceJoinRequestRequest],
) (*connect.Response[pb.RespondDaemonDeviceJoinRequestResponse], error) {
	f.gotReq = req.Msg
	return connect.NewResponse(&pb.RespondDaemonDeviceJoinRequestResponse{
		JoinRequest: &pb.DeviceJoinRequest{
			Id:        req.Msg.GetId(),
			State:     pb.DeviceJoinRequestState_DEVICE_JOIN_REQUEST_STATE_CANCELED,
			ExpiresAt: timestamppb.New(time.Now().Add(time.Minute)),
		},
	}), nil
}

func TestLocalDenyJoinRequest(t *testing.T) {
	t.Parallel()
	client := &fakeJoinRespondClient{}
	remote := &DeviceJoinRemote{
		Roster: &DeviceRosterRemote{
			Client: client,
			Token:  func() string { return "tok" },
		},
	}
	got, err := remote.Respond(context.Background(), "jr-deny-1", deviceroster.JoinStep{Kind: "deny"})
	if err != nil {
		t.Fatalf("Respond deny: %v", err)
	}
	if got.State != "canceled" {
		t.Fatalf("state = %q, want canceled", got.State)
	}
	if client.gotReq == nil || client.gotReq.GetDeny() == nil {
		t.Fatalf("expected Deny step on upstream RPC, got %+v", client.gotReq)
	}
}
