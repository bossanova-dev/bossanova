package server

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/devicekey"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type rosterApprovalFixture struct {
	*readinessFixture
	ownPub, peerPub ed25519.PublicKey
	peerDevice      []byte
	own, peer       *pb.AgentCredentialDevice
	roster          map[string]core.Device
	trustChanges    int
}

func newRosterApprovalFixture(t *testing.T) *rosterApprovalFixture {
	t.Helper()
	f := &rosterApprovalFixture{readinessFixture: newReadinessFixture(t)}
	f.ownPub = f.service.config.IdentityKey.Public().(ed25519.PublicKey)
	peerPub, peerIdentity, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	peerKey, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f.peerPub, f.peerDevice = peerPub, peerKey.PublicKey().Bytes()
	f.own = &pb.AgentCredentialDevice{DaemonId: "self", Status: "enrolled", ApprovedByDaemonId: "self", IdentityPublicKey: f.ownPub, DevicePublicKey: f.ownKey}
	f.peer = &pb.AgentCredentialDevice{DaemonId: "peer", Status: "pending", IdentityPublicKey: peerPub, DevicePublicKey: f.peerDevice, ExpiresAt: timestamppb.New(f.now.Add(time.Hour))}
	f.peer.RequestSignature, err = devicekey.SignEnrollmentRequest(peerIdentity, devicekey.EnrollmentRequest{DaemonID: "peer", DevicePub: f.peerDevice})
	if err != nil {
		t.Fatal(err)
	}
	f.rpc.devices = []*pb.AgentCredentialDevice{f.own, f.peer}
	f.roster = map[string]core.Device{
		string(f.ownPub): {Kind: core.DeviceKindDaemon, CloudID: "self", SigningPub: f.ownPub, Active: true},
		string(peerPub):  {Kind: core.DeviceKindDaemon, CloudID: "peer", SigningPub: peerPub, Active: true},
	}
	f.service.config.Roster = enrollmentRosterProjection{devices: f.roster}
	f.service.config.OnTrustChanged = func(context.Context) { f.trustChanges++ }
	return f
}

func (f *rosterApprovalFixture) peerApproved() bool {
	return f.rpc.approvals == 1 && devicekey.VerifyApproval(f.ownPub, devicekey.Approval{ApproverDaemonID: "self", DaemonID: "peer", DevicePub: f.peerDevice}, f.rpc.signature)
}

func TestApproveRosterMembersApprovesPendingRosterDaemon(t *testing.T) {
	f := newRosterApprovalFixture(t)
	if err := f.service.ApproveRosterMembers(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !f.peerApproved() || f.trustChanges != 1 {
		t.Fatalf("approvals=%d trust changes=%d", f.rpc.approvals, f.trustChanges)
	}
}

func TestApproveRosterMembersRefusesUnprovenRequests(t *testing.T) {
	for name, mutate := range map[string]func(*rosterApprovalFixture){
		"not on roster": func(f *rosterApprovalFixture) { delete(f.roster, string(f.peerPub)) },
		"revoked from roster": func(f *rosterApprovalFixture) {
			f.roster[string(f.peerPub)] = withActive(f.roster[string(f.peerPub)], false)
		},
		"browser roster entry": func(f *rosterApprovalFixture) {
			f.roster[string(f.peerPub)] = withKind(f.roster[string(f.peerPub)], core.DeviceKindBrowser)
		},
		"cloud id mismatch": func(f *rosterApprovalFixture) {
			f.roster[string(f.peerPub)] = withCloudID(f.roster[string(f.peerPub)], "other")
		},
		"bad request signature": func(f *rosterApprovalFixture) { f.peer.RequestSignature[0] ^= 1 },
		"substituted device key": func(f *rosterApprovalFixture) {
			f.peer.DevicePublicKey = append([]byte(nil), f.ownKey...)
		},
		"expired request":           func(f *rosterApprovalFixture) { f.peer.ExpiresAt = timestamppb.New(f.now) },
		"request without expiry":    func(f *rosterApprovalFixture) { f.peer.ExpiresAt = nil },
		"approver pending":          func(f *rosterApprovalFixture) { f.own.Status = "pending" },
		"approver registry revoked": func(f *rosterApprovalFixture) { f.own.Status = "revoked" },
		"approver stale device key": func(f *rosterApprovalFixture) { f.own.DevicePublicKey = f.peerDevice },
		"approver not on roster":    func(f *rosterApprovalFixture) { delete(f.roster, string(f.ownPub)) },
		"approver cloud id mismatch": func(f *rosterApprovalFixture) {
			f.roster[string(f.ownPub)] = withCloudID(f.roster[string(f.ownPub)], "elsewhere")
		},
		"no verified roster": func(f *rosterApprovalFixture) { f.service.config.Roster = enrollmentRosterProjection{} },
	} {
		t.Run(name, func(t *testing.T) {
			f := newRosterApprovalFixture(t)
			mutate(f)
			if err := f.service.ApproveRosterMembers(t.Context()); err != nil {
				t.Fatal(err)
			}
			if f.rpc.approvals != 0 || f.trustChanges != 0 {
				t.Fatalf("approvals=%d trust changes=%d", f.rpc.approvals, f.trustChanges)
			}
		})
	}
}

func TestApproveRosterMembersFailsClosedOnRosterError(t *testing.T) {
	f := newRosterApprovalFixture(t)
	rosterErr := errors.New("roster scope changed")
	f.service.config.Roster = enrollmentRosterProjection{devices: f.roster, err: rosterErr}
	if err := f.service.ApproveRosterMembers(t.Context()); !errors.Is(err, rosterErr) {
		t.Fatalf("err=%v", err)
	}
	if f.rpc.approvals != 0 {
		t.Fatal("approved while the roster could not be read")
	}
}

func withActive(d core.Device, active bool) core.Device {
	d.Active = active
	return d
}

func withKind(d core.Device, kind core.DeviceKind) core.Device {
	d.Kind = kind
	return d
}

func withCloudID(d core.Device, id string) core.Device {
	d.CloudID = id
	return d
}
