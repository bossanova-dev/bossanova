package server

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/recurser/bossd/internal/domain"

	"connectrpc.com/connect"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/credsync"
	"github.com/recurser/bossd/internal/devicekey"
	"github.com/recurser/bossd/internal/deviceroster"
)

type enrollmentRosterProjection struct {
	devices map[string]core.Device
	err     error
}

func (r enrollmentRosterProjection) CredentialDevices() (map[string]core.Device, error) {
	return r.devices, r.err
}

func TestRosterEnrollmentIgnoresUnsignedRevocation_DeviceRoster_AC285204(t *testing.T) {
	for _, visible := range []bool{false, true} {
		t.Run(map[bool]string{false: "rejected request", true: "revoked row"}[visible], func(t *testing.T) {
			pub, identity, _ := ed25519.GenerateKey(rand.Reader)
			key, _ := ecdh.X25519().GenerateKey(rand.Reader)
			rpc := &credentialDeviceRPCSpy{rejectAllKeys: true}
			if visible {
				rpc.devices = []*pb.AgentCredentialDevice{{DaemonId: "self", Status: "revoked", DevicePublicKey: key.PublicKey().Bytes()}}
			}
			rotations := 0
			service := NewCredentialDeviceService(CredentialDeviceConfig{DaemonID: "self", IdentityKey: identity, Client: rpc, SessionToken: func() string { return "daemon-session" },
				Roster:    enrollmentRosterProjection{devices: map[string]core.Device{string(pub): {CloudID: "self", Active: true}}},
				LoadKey:   func(string) (*ecdh.PrivateKey, error) { return key, nil },
				RotateKey: func(string) (*ecdh.PrivateKey, error) { rotations++; return ecdh.X25519().GenerateKey(rand.Reader) },
			})
			err := service.EnsureEnrollment(context.Background())
			if visible && err != nil {
				t.Fatal(err)
			}
			if !visible && err == nil {
				t.Fatal("expected untrusted relay's enrollment refusal")
			}
			if rotations != 0 {
				t.Fatal("unsigned cloud revocation rotated a roster-active daemon's local key")
			}
		})
	}
}

func TestRosterEnrollmentFailsClosed(t *testing.T) {
	pub, identity, _ := ed25519.GenerateKey(rand.Reader)
	for _, r := range []enrollmentRosterProjection{{devices: map[string]core.Device{string(pub): {CloudID: "self", Active: false}}}, {err: errors.New("roster scope changed")}} {
		rpc := &credentialDeviceRPCSpy{}
		loaded := false
		service := NewCredentialDeviceService(CredentialDeviceConfig{DaemonID: "self", IdentityKey: identity, Client: rpc, Roster: r, LoadKey: func(string) (*ecdh.PrivateKey, error) { loaded = true; return ecdh.X25519().GenerateKey(rand.Reader) }})
		err := service.EnsureEnrollment(context.Background())
		if err == nil || loaded || rpc.enrollments != 0 {
			t.Fatal("unavailable/revoked roster changed local enrollment")
		}
		if r.err == nil && !errors.Is(err, credsync.ErrOwnDeviceUnverified) {
			t.Fatalf("revoked roster error=%v", err)
		}
	}
}

type credentialRevokeRoster struct {
	RosterDevices
	devices []deviceroster.DeviceDetails
	signErr error
	revoked []string
	state   string
}

func (r *credentialRevokeRoster) Devices(context.Context) (deviceroster.RosterDetails, error) {
	return deviceroster.RosterDetails{Devices: r.devices, Status: deviceroster.Status{State: r.state}}, nil
}
func (r *credentialRevokeRoster) SignRevoke(_ context.Context, id string) error {
	r.revoked = append(r.revoked, id)
	if r.signErr == nil {
		for i := range r.devices {
			if r.devices[i].Device.ID == id {
				r.devices[i].Device.Active = false
			}
		}
	}
	return r.signErr
}

func TestRosterRevokeUpdatesCredentialRegistry(t *testing.T) {
	for _, tc := range []struct {
		name           string
		kind           core.DeviceKind
		inactive       bool
		signErr        error
		registryErr    error
		registryStatus string
		listErr        error
		wantCalls      int
		wantErr        bool
	}{
		{name: "daemon", kind: core.DeviceKindDaemon, wantCalls: 1},
		{name: "retry after roster revocation", kind: core.DeviceKindDaemon, inactive: true, wantCalls: 1},
		{name: "never enrolled", kind: core.DeviceKindDaemon, registryErr: connect.NewError(connect.CodeNotFound, errors.New("not enrolled")), wantCalls: 1},
		{name: "missing registry row", kind: core.DeviceKindDaemon, registryErr: connect.NewError(connect.CodeFailedPrecondition, errors.New("invalid device state")), wantCalls: 1},
		{name: "already revoked registry row", kind: core.DeviceKindDaemon, registryStatus: "revoked", registryErr: connect.NewError(connect.CodeFailedPrecondition, errors.New("invalid device state")), wantCalls: 1},
		{name: "registry confirmation unavailable", kind: core.DeviceKindDaemon, listErr: errors.New("list offline"), registryErr: connect.NewError(connect.CodeFailedPrecondition, errors.New("invalid device state")), wantCalls: 1, wantErr: true},
		{name: "active registry row", kind: core.DeviceKindDaemon, registryStatus: "enrolled", registryErr: connect.NewError(connect.CodeFailedPrecondition, errors.New("invalid device state")), wantCalls: 1, wantErr: true},
		{name: "registry unavailable", kind: core.DeviceKindDaemon, registryErr: errors.New("offline"), wantCalls: 1, wantErr: true},
		{name: "roster failure", kind: core.DeviceKindDaemon, signErr: errors.New("offline"), wantErr: true},
		{name: "browser", kind: core.DeviceKindBrowser},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pub, identity, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			roster := &credentialRevokeRoster{signErr: tc.signErr, devices: []deviceroster.DeviceDetails{{Device: core.Device{ID: "roster-target", CloudID: "cloud-target", Kind: tc.kind, Active: !tc.inactive}}}}
			rpc := &credentialDeviceRPCSpy{listErr: tc.listErr, onRevocation: func(req *connect.Request[pb.RevokeAgentCredentialDeviceRequest]) error {
				if roster.devices[0].Device.Active {
					t.Fatal("registry revoked before signed roster revocation")
				}
				if req.Msg.DaemonId != "cloud-target" || req.Header().Get("Authorization") != "Bearer session" || !devicekey.VerifyRevocation(pub, devicekey.Revocation{RevokerDaemonID: "self", DaemonID: "cloud-target"}, req.Msg.RevocationSignature) {
					t.Fatal("registry revocation lacks authenticated, signed cloud identity")
				}
				return tc.registryErr
			}}
			if tc.registryStatus != "" {
				rpc.devices = []*pb.AgentCredentialDevice{{DaemonId: "cloud-target", Status: tc.registryStatus, IdentityPublicKey: pub, DevicePublicKey: bytes.Repeat([]byte{1}, 32)}}
			}
			s := &Server{rosterDevices: roster, credentialDevices: NewCredentialDeviceService(CredentialDeviceConfig{DaemonID: "self", IdentityKey: identity, Client: rpc, SessionToken: func() string { return "session" }})}
			req := connect.NewRequest(&pb.RevokeRosterDeviceRequest{DeviceId: "roster-target"})
			_, err = s.RevokeRosterDevice(context.Background(), req)
			if (err != nil) != tc.wantErr || rpc.revocations != tc.wantCalls {
				t.Fatalf("err=%v calls=%d, want error=%v calls=%d", err, rpc.revocations, tc.wantErr, tc.wantCalls)
			}
			if tc.inactive && len(roster.revoked) != 0 {
				t.Fatal("retry appended a duplicate roster revocation")
			}
			if tc.registryErr != nil && tc.wantErr {
				if !strings.Contains(err.Error(), "boss devices revoke roster-target") {
					t.Fatalf("missing retry guidance: %v", err)
				}
				rpc.onRevocation = nil
				_, err = s.RevokeRosterDevice(context.Background(), req)
				if err != nil || rpc.revocations != 2 || len(roster.revoked) != 1 {
					t.Fatalf("retry err=%v registry calls=%d roster calls=%v", err, rpc.revocations, roster.revoked)
				}
			}
		})
	}
}

func TestCredentialDeviceRevokeSignsRosterRevocation_DeviceRoster_AC285203(t *testing.T) {
	member := func(id, cloudID string, kind core.DeviceKind, active bool) deviceroster.DeviceDetails {
		return deviceroster.DeviceDetails{Device: core.Device{ID: id, CloudID: cloudID, Kind: kind, Active: active}}
	}
	for _, tc := range []struct {
		name        string
		target      string
		devices     []deviceroster.DeviceDetails
		signErr     error
		wantRevoked []string
		wantErr     bool
	}{
		{name: "roster member", devices: []deviceroster.DeviceDetails{member("browser", "target", core.DeviceKindBrowser, true), member("roster-target", "target", core.DeviceKindDaemon, true)}, wantRevoked: []string{"roster-target"}},
		{name: "absent from roster", devices: []deviceroster.DeviceDetails{member("already", "target", core.DeviceKindDaemon, false)}},
		{name: "own daemon", target: "self", devices: []deviceroster.DeviceDetails{member("roster-self", "self", core.DeviceKindDaemon, true)}, wantErr: true},
		{name: "roster revocation fails", devices: []deviceroster.DeviceDetails{member("roster-target", "target", core.DeviceKindDaemon, true)}, signErr: deviceroster.ErrNotMember, wantRevoked: []string{"roster-target"}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, identity, _ := ed25519.GenerateKey(rand.Reader)
			rpc := &credentialDeviceRPCSpy{}
			roster := &credentialRevokeRoster{devices: tc.devices, signErr: tc.signErr}
			s := &Server{credentialDevices: NewCredentialDeviceService(CredentialDeviceConfig{DaemonID: "self", IdentityKey: identity, Client: rpc}), rosterDevices: roster}
			target := tc.target
			if target == "" {
				target = "target"
			}
			_, err := s.RevokeAgentCredentialDevice(context.Background(), connect.NewRequest(&pb.RevokeAgentCredentialDeviceRequest{DaemonId: target}))
			if (err != nil) != tc.wantErr {
				t.Fatalf("revoke error = %v, want error %v", err, tc.wantErr)
			}
			if rpc.revocations != 1 || len(roster.revoked) != len(tc.wantRevoked) || (len(tc.wantRevoked) == 1 && roster.revoked[0] != tc.wantRevoked[0]) {
				t.Fatalf("registry revocations %d, roster revocations %v, want 1 and %v", rpc.revocations, roster.revoked, tc.wantRevoked)
			}
		})
	}
}

func TestCredentialDeviceApproveRefusesRosterMember(t *testing.T) {
	f := newReadinessFixture(t)
	f.rpc.devices = []*pb.AgentCredentialDevice{{DaemonId: "target", Status: "pending", IdentityPublicKey: f.bootPub, DevicePublicKey: f.ownKey}}
	s := &Server{credentialDevices: f.service, rosterDevices: &credentialRevokeRoster{state: deviceroster.Member}}
	_, err := s.ApproveAgentCredentialDevice(context.Background(), connect.NewRequest(&pb.ApproveAgentCredentialDeviceRequest{DaemonId: "target"}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "boss devices approve") {
		t.Fatalf("err=%v", err)
	}
}

func TestViewerDeviceApproveRefusesRosterMember(t *testing.T) {
	s := &Server{rosterDevices: &credentialRevokeRoster{state: deviceroster.Member}}
	_, err := s.ApproveViewerDevice(context.Background(), connect.NewRequest(&pb.ApproveViewerDeviceRequest{ViewerDeviceId: "target"}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "boss devices approve") {
		t.Fatalf("err=%v", err)
	}
}

func TestViewerDeviceRevokeRosterBeforeLocalPin_DeviceRoster_AC285701(t *testing.T) {
	for _, fails := range []bool{false, true} {
		t.Run(fmt.Sprint(fails), func(t *testing.T) {
			roster := &credentialRevokeRoster{state: deviceroster.Member, devices: []deviceroster.DeviceDetails{{Device: core.Device{ID: "roster-viewer", CloudID: "viewer", Kind: core.DeviceKindBrowser, Active: true}}}}
			if fails {
				roster.signErr = errors.New("offline")
			}
			pins := &viewerApprovalMemory{entries: map[string]*domain.ViewerDeviceApproval{"viewer": {ViewerDeviceID: "viewer"}}}
			approvals := NewViewerApprovals(pins, nil, nil, nil)
			revoked, cancel := approvals.Subscribe("viewer")
			defer cancel()
			s := &Server{viewerApprovals: approvals, rosterDevices: roster, rosterViewerRevoker: roster}
			_, err := s.RevokeViewerDevice(context.Background(), connect.NewRequest(&pb.RevokeViewerDeviceRequest{ViewerDeviceId: "viewer"}))
			if (err != nil) != fails || len(roster.revoked) != 1 || roster.revoked[0] != "roster-viewer" {
				t.Fatalf("err=%v roster=%v", err, roster.revoked)
			}
			if (pins.entries["viewer"] != nil) != fails {
				t.Fatal("local pin changed before roster revocation succeeded")
			}
			select {
			case <-revoked:
				if fails {
					t.Fatal("live attach closed despite failed revocation")
				}
			default:
				if !fails {
					t.Fatal("attach not closed")
				}
			}
		})
	}
}

func (r *credentialRevokeRoster) RevokeBrowser(ctx context.Context, id string) error {
	for _, device := range r.devices {
		if device.Device.Active && device.Device.Kind == core.DeviceKindBrowser && device.Device.CloudID == id {
			return r.SignRevoke(ctx, device.Device.ID)
		}
	}
	return nil
}
