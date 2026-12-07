package account

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

type credentialDeviceCLIStub struct{ Client }

func (*credentialDeviceCLIStub) ListRosterDevices(context.Context) (*pb.ListRosterDevicesResponse, error) {
	return &pb.ListRosterDevicesResponse{OwnDeviceId: "self", HasRecoveryKey: true, Devices: []*pb.RosterDevice{{DeviceId: "trusted", Fingerprint: "ABCD", IsActive: true}}}, nil
}
func TestAccountDevicesDeprecatedMutations_Accounts_AC285701(t *testing.T) {
	for _, action := range []string{"approve", "request"} {
		t.Run(action, func(t *testing.T) {
			called := false
			cmd := New(func(*cobra.Command) (Client, error) { called = true; return &credentialDeviceCLIStub{}, nil }, nil, nil, nil, nil)
			args := []string{"devices", action}
			if action != "request" {
				args = append(args, "target")
			}
			cmd.SetArgs(args)
			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), "boss devices "+action) || called {
				t.Fatalf("err=%v connected=%t", err, called)
			}
		})
	}
}
func TestAccountDevicesReadsRoster(t *testing.T) {
	for _, action := range []string{"status", "ls", "list"} {
		t.Run(action, func(t *testing.T) {
			cmd := New(func(*cobra.Command) (Client, error) { return &credentialDeviceCLIStub{}, nil }, nil, nil, nil, nil)
			var out, notice bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&notice)
			cmd.SetArgs([]string{"devices", action, "--json"})
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), `"device_id":"trusted"`) || !strings.Contains(notice.String(), "boss devices list") {
				t.Fatalf("out=%s notice=%s", &out, &notice)
			}
		})
	}
}

type credentialPinCLIStub struct {
	Client
	status   string
	roster   bool
	renewed  int
	approved *pb.ApproveAgentCredentialDeviceRequest
}

func (s *credentialPinCLIStub) GetAgentCredentialDeviceStatus(context.Context) (*pb.GetAgentCredentialDeviceStatusResponse, error) {
	return &pb.GetAgentCredentialDeviceStatusResponse{Device: &pb.AgentCredentialDevice{DaemonId: "boot", Fingerprint: "VERIFIED-FP"}}, nil
}
func (s *credentialPinCLIStub) ListAgentCredentialDevices(context.Context) (*pb.ListAgentCredentialDevicesResponse, error) {
	return &pb.ListAgentCredentialDevicesResponse{Devices: []*pb.AgentCredentialDevice{{DaemonId: "boot", Status: s.status, IdentityPublicKey: bytes.Repeat([]byte{7}, 32)}}}, nil
}
func (s *credentialPinCLIStub) ListRosterDevices(context.Context) (*pb.ListRosterDevicesResponse, error) {
	id, err := core.DeviceID(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		return nil, err
	}
	state := "unverified"
	if s.roster {
		state = "member"
	}
	return &pb.ListRosterDevicesResponse{MembershipStatus: state, Devices: []*pb.RosterDevice{{DeviceId: id, IsActive: s.roster}}}, nil
}
func (s *credentialPinCLIStub) RenewAgentCredentialDeviceEnrollment(context.Context) (*pb.RenewAgentCredentialDeviceEnrollmentResponse, error) {
	s.renewed++
	return &pb.RenewAgentCredentialDeviceEnrollmentResponse{Device: &pb.AgentCredentialDevice{DaemonId: "boot", Status: "pending", Fingerprint: "VERIFIED-FP"}}, nil
}
func (s *credentialPinCLIStub) ApproveAgentCredentialDevice(_ context.Context, req *pb.ApproveAgentCredentialDeviceRequest) error {
	s.approved = req
	return nil
}
func TestCredentialPinRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, status     string
		args             []string
		wantErr, wantPin bool
		roster           bool
		wantRenew        bool
	}{
		{name: "local fingerprint"},
		{name: "enrolled", status: "enrolled", args: []string{"boot", "--fingerprint", "VERIFIED-FP"}, wantPin: true},
		{name: "pending without roster", status: "pending", args: []string{"boot", "--fingerprint", "VERIFIED-FP"}, wantErr: true},
		{name: "pending roster member", status: "pending", args: []string{"boot", "--fingerprint", "VERIFIED-FP"}, roster: true, wantPin: true},
		{name: "renew roster member", args: []string{"--renew"}, roster: true, wantRenew: true},
		{name: "renew without roster", args: []string{"--renew"}, wantErr: true},
		{name: "renew on wrong machine", args: []string{"boot", "--renew"}, wantErr: true},
		{name: "revoked", status: "revoked", args: []string{"boot", "--fingerprint", "VERIFIED-FP"}, wantErr: true},
		{name: "missing fingerprint", status: "enrolled", args: []string{"boot"}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub := &credentialPinCLIStub{status: tc.status, roster: tc.roster}
			cmd := New(func(*cobra.Command) (Client, error) { return stub, nil }, nil, nil, nil, nil)
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetArgs(append([]string{"devices", "pin"}, tc.args...))
			err := cmd.Execute()
			if (err != nil) != tc.wantErr || (stub.approved != nil) != tc.wantPin {
				t.Fatalf("err=%v approved=%v", err, stub.approved)
			}
			if (stub.renewed == 1) != tc.wantRenew {
				t.Fatalf("renewed=%d", stub.renewed)
			}
			if tc.wantPin && (stub.approved.DaemonId != "boot" || stub.approved.Fingerprint != "VERIFIED-FP") {
				t.Fatalf("pin=%v", stub.approved)
			}
			if len(tc.args) == 0 && !strings.Contains(out.String(), "VERIFIED-FP") {
				t.Fatalf("output=%s", &out)
			}
		})
	}
}

type legacyCredentialRevokeCLIStub struct {
	Client
	revoked string
	err     error
}

func (s *legacyCredentialRevokeCLIStub) RevokeAgentCredentialDevice(_ context.Context, req *pb.RevokeAgentCredentialDeviceRequest) error {
	s.revoked = req.DaemonId
	return s.err
}

func TestAccountDevicesRevokeLegacyCredential(t *testing.T) {
	for _, fails := range []bool{false, true} {
		t.Run(fmt.Sprint(fails), func(t *testing.T) {
			stub := &legacyCredentialRevokeCLIStub{}
			if fails {
				stub.err = errors.New("registry offline")
			}
			cmd := New(func(*cobra.Command) (Client, error) { return stub, nil }, nil, nil, nil, nil)
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetArgs([]string{"devices", "revoke", "lost-daemon"})
			err := cmd.Execute()
			if stub.revoked != "lost-daemon" || !errors.Is(err, stub.err) {
				t.Fatalf("revoked=%s err=%v", stub.revoked, err)
			}
			if fails && strings.Contains(out.String(), "Revoked credential device") {
				t.Fatalf("reported success on failure: %s", &out)
			}
		})
	}
}
