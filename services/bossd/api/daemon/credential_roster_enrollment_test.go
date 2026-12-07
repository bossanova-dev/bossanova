package server

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"

	"connectrpc.com/connect"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/credsync"
	"github.com/recurser/bossd/internal/devicekey"
	"github.com/recurser/bossd/internal/deviceroster"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type rosterEnrollmentRPC struct{ credentialDeviceRPCSpy }

func (r *rosterEnrollmentRPC) ApproveAgentCredentialDevice(ctx context.Context, req *connect.Request[pb.ApproveAgentCredentialDeviceRequest]) (*connect.Response[pb.ApproveAgentCredentialDeviceResponse], error) {
	response, err := r.credentialDeviceRPCSpy.ApproveAgentCredentialDevice(ctx, req)
	if err == nil {
		for _, d := range r.devices {
			if d.DaemonId == req.Msg.DaemonId {
				d.Status = "enrolled"
				d.ApprovedByDaemonId = "self"
				d.ApprovalSignature = req.Msg.ApprovalSignature
			}
		}
	}
	return response, err
}

func TestCredentialEnrollmentRequiresRosterGrantAndCurrentFingerprint(t *testing.T) {
	for _, scenario := range []string{"verified", "not on roster", "revoked", "wrong cloud id", "substituted identity", "archived request", "wrong fingerprint"} {
		t.Run(scenario, func(t *testing.T) {
			f := newReadinessFixture(t)
			ownPub := f.service.config.IdentityKey.Public().(ed25519.PublicKey)
			pub, identity, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			key, err := ecdh.X25519().GenerateKey(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			target := &pb.AgentCredentialDevice{DaemonId: "target", Status: "pending", IdentityPublicKey: pub, DevicePublicKey: key.PublicKey().Bytes(), ExpiresAt: timestamppb.New(time.Now().Add(time.Hour))}
			currentFingerprint := rosterFingerprint(t, pub, key.PublicKey().Bytes())
			if scenario == "archived request" {
				old, err := ecdh.X25519().GenerateKey(rand.Reader)
				if err != nil {
					t.Fatal(err)
				}
				target.DevicePublicKey = old.PublicKey().Bytes()
			}
			target.RequestSignature, err = devicekey.SignEnrollmentRequest(identity, devicekey.EnrollmentRequest{DaemonID: "target", DevicePub: target.DevicePublicKey})
			if err != nil {
				t.Fatal(err)
			}
			own := &pb.AgentCredentialDevice{DaemonId: "self", Status: "enrolled", ApprovedByDaemonId: "self", IdentityPublicKey: ownPub, DevicePublicKey: f.ownKey}
			own.ApprovalSignature, err = devicekey.SignApproval(f.service.config.IdentityKey, devicekey.Approval{ApproverDaemonID: "self", DaemonID: "self", DevicePub: f.ownKey})
			if err != nil {
				t.Fatal(err)
			}
			rpc := &rosterEnrollmentRPC{credentialDeviceRPCSpy: credentialDeviceRPCSpy{devices: []*pb.AgentCredentialDevice{own, target}}}
			f.service.config.Client = rpc
			member := core.Device{Kind: core.DeviceKindDaemon, CloudID: "target", SigningPub: pub, Active: true}
			switch scenario {
			case "not on roster":
				member = core.Device{}
			case "revoked":
				member.Active = false
			case "wrong cloud id":
				member.CloudID = "other"
			case "substituted identity":
				target.IdentityPublicKey = ownPub
			case "wrong fingerprint":
				currentFingerprint = "wrong"
			}
			f.service.config.Roster = enrollmentRosterProjection{devices: map[string]core.Device{
				string(ownPub): {Kind: core.DeviceKindDaemon, CloudID: "self", SigningPub: ownPub, Active: true},
				string(pub):    member,
			}}
			roster := &credentialRevokeRoster{state: deviceroster.Member, devices: []deviceroster.DeviceDetails{{Device: member}}}
			s := &Server{credentialDevices: f.service, rosterDevices: roster}
			if err := f.pins.Pin("self", ownPub); err != nil {
				t.Fatal(err)
			}
			if err := f.service.EnsureEnrollment(t.Context()); err != nil {
				t.Fatal(err)
			}
			if rpc.approvals != 0 {
				t.Fatal("stored enrollment request silently granted credential access")
			}
			_, err = s.ApproveAgentCredentialDevice(t.Context(), connect.NewRequest(&pb.ApproveAgentCredentialDeviceRequest{DaemonId: "target", Fingerprint: currentFingerprint}))
			if scenario != "verified" {
				if err == nil || rpc.approvals != 0 {
					t.Fatalf("unverified credential key was approved: %v %d", err, rpc.approvals)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if rpc.approvals != 1 || !devicekey.VerifyApproval(ownPub, devicekey.Approval{ApproverDaemonID: "self", DaemonID: "target", DevicePub: key.PublicKey().Bytes()}, target.ApprovalSignature) {
				t.Fatal("missing current-key approval")
			}
			targetService := NewCredentialDeviceService(CredentialDeviceConfig{DaemonID: "target", IdentityKey: identity, Client: rpc, PinnedIdentity: f.pins.PinnedIdentity, LoadKey: func(string) (*ecdh.PrivateKey, error) { return key, nil }})
			if got := targetService.RefreshReadiness(t.Context()); got.State != credsync.ReadinessReady {
				t.Fatalf("approved daemon remains blocked: %+v", got)
			}
		})
	}
}
