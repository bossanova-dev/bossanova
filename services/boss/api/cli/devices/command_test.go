package devices

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type deviceCommandStub struct {
	listCalls, pendingCalls, requestCalls, beginCalls int
	list                                              *pb.ListRosterDevicesResponse
	pending                                           *pb.ListLocalDeviceJoinRequestsResponse
	join                                              *pb.LocalDeviceJoinRequest
	confirm                                           *pb.ConfirmDeviceJoinApprovalRequest
	revoke                                            *pb.RevokeRosterDeviceRequest
	recoveryKey, recoveryEntry                        []byte
	recoverySubmit                                    *pb.SubmitRecoveryAddRequest
	prepares                                          int
	recoveryErr                                       error
	pendingErr                                        error
	beginErr                                          error
}

func (s *deviceCommandStub) ListRosterDevices(context.Context) (*pb.ListRosterDevicesResponse, error) {
	s.listCalls++
	if s.list == nil {
		s.list = &pb.ListRosterDevicesResponse{MembershipStatus: "not-member"}
	}
	if s.listCalls > 1 {
		s.list.MembershipStatus = "member"
	}
	return s.list, nil
}
func (s *deviceCommandStub) ListDeviceJoinRequests(context.Context) (*pb.ListLocalDeviceJoinRequestsResponse, error) {
	s.pendingCalls++
	if s.pendingErr != nil {
		return nil, s.pendingErr
	}
	return s.pending, nil
}
func (s *deviceCommandStub) RequestDeviceJoin(context.Context, *pb.RequestDeviceJoinRequest) (*pb.RequestDeviceJoinResponse, error) {
	s.requestCalls++
	return &pb.RequestDeviceJoinResponse{JoinRequest: s.join}, nil
}
func (s *deviceCommandStub) GetDeviceJoinRequest(context.Context, *pb.GetLocalDeviceJoinRequestRequest) (*pb.GetLocalDeviceJoinRequestResponse, error) {
	return &pb.GetLocalDeviceJoinRequestResponse{JoinRequest: s.join}, nil
}
func (s *deviceCommandStub) BeginDeviceJoinApproval(context.Context, *pb.BeginDeviceJoinApprovalRequest) (*pb.BeginDeviceJoinApprovalResponse, error) {
	s.beginCalls++
	if s.beginErr != nil {
		return nil, s.beginErr
	}
	return &pb.BeginDeviceJoinApprovalResponse{Code: "012345"}, nil
}
func (s *deviceCommandStub) ConfirmDeviceJoinApproval(_ context.Context, r *pb.ConfirmDeviceJoinApprovalRequest) error {
	s.confirm = r
	return nil
}
func (s *deviceCommandStub) RevokeRosterDevice(_ context.Context, r *pb.RevokeRosterDeviceRequest) error {
	s.revoke = r
	return nil
}
func executeDevices(s *deviceCommandStub, input string, args ...string) (string, error) {
	c := New(func(*cobra.Command) (Client, error) { return s, nil })
	var out bytes.Buffer
	c.SetOut(&out)
	c.SetErr(&out)
	c.SetIn(strings.NewReader(input))
	c.SetArgs(args)
	e := c.Execute()
	return out.String(), e
}
func TestDeviceCommands_DeviceRoster_AC284904(t *testing.T) {
	s := &deviceCommandStub{list: &pb.ListRosterDevicesResponse{OwnDeviceId: "self", MembershipStatus: "member", Devices: []*pb.RosterDevice{{DeviceId: "self", Fingerprint: "ABCD-EFGH-IJKL-MNOP", Label: "laptop", IsActive: true}}}, pending: &pb.ListLocalDeviceJoinRequestsResponse{JoinRequests: []*pb.LocalDeviceJoinRequest{{Id: "pending"}}}}
	out, e := executeDevices(s, "", "list")
	if e != nil || !strings.Contains(out, "ABCD-EFGH-IJKL-MNOP") || s.listCalls != 1 {
		t.Fatalf("list: %q %v", out, e)
	}
	out, e = executeDevices(s, "", "list", "--json")
	var v map[string]any
	if e != nil || json.Unmarshal([]byte(out), &v) != nil || v["own_device_id"] != "self" {
		t.Fatalf("json: %q %v", out, e)
	}
	out, e = executeDevices(s, "", "pending")
	if e != nil || !strings.Contains(out, "pending") || s.pendingCalls != 1 {
		t.Fatalf("pending: %q %v", out, e)
	}
}
func TestDeviceApproveComparison_DeviceRoster_AC284904(t *testing.T) {
	for _, tc := range []struct {
		input           string
		args            []string
		approved, begin bool
	}{
		{"", []string{"approve", "request", "--yes"}, false, false},
		{"n\n", []string{"approve", "request"}, false, true},
		{"y\n", []string{"approve", "request"}, true, true},
		{"", []string{"approve", "request", "--scan", "https://app.bossanova.dev/devices/approve#payload"}, true, false},
	} {
		s := &deviceCommandStub{}
		out, e := executeDevices(s, tc.input, tc.args...)
		if (s.confirm != nil) != tc.approved || (s.beginCalls > 0) != tc.begin {
			t.Fatalf("%v: out=%q err=%v calls=%+v", tc.args, out, e, s)
		}
		if tc.begin && !strings.Contains(out, "012345") {
			t.Fatal(out)
		}
		if s.confirm != nil && len(tc.args) > 2 && s.confirm.ScannedPayload != "payload" {
			t.Fatal(s.confirm)
		}
	}
}
func TestDeviceApproveRequesterTimeout(t *testing.T) {
	unavailable := rpcerr.New(rpcerr.Unavailable, errors.New("daemon down"))
	for _, tc := range []struct {
		name   string
		err    error
		silent bool
	}{
		{"daemon wait deadline", rpcerr.New(rpcerr.DeadlineExceeded, errors.New("requester silent")), true},
		{"client deadline", context.DeadlineExceeded, true},
		{"other failure", unavailable, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &deviceCommandStub{beginErr: tc.err}
			_, e := executeDevices(s, "y\n", "approve", "request")
			if errors.Is(e, errRequesterSilent) != tc.silent || s.confirm != nil {
				t.Fatalf("err=%v confirm=%v", e, s.confirm)
			}
			if !tc.silent && !errors.Is(e, unavailable) {
				t.Fatalf("lost the daemon error: %v", e)
			}
		})
	}
}
func TestDeviceRevokeConfirmation_DeviceRoster_AC284904(t *testing.T) {
	for _, tc := range []struct {
		input string
		args  []string
		want  bool
	}{{"", []string{"revoke", "device"}, false}, {"y\n", []string{"revoke", "device"}, true}, {"", []string{"revoke", "device", "--yes"}, true}} {
		s := &deviceCommandStub{}
		_, _ = executeDevices(s, tc.input, tc.args...)
		if (s.revoke != nil) != tc.want {
			t.Fatalf("%v revoked=%v", tc.args, s.revoke)
		}
	}
}
func TestDeviceRequestQRAndCode_DeviceRoster_AC284904(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &deviceCommandStub{join: &pb.LocalDeviceJoinRequest{Id: "request", RequesterPayload: "payload", Code: "012345", State: "revealed", ExpiresAt: timestamppb.New(time.Now().Add(time.Minute))}}
		out, e := executeDevices(s, "", "request")
		if e != nil || !strings.Contains(out, "/devices/approve#payload") || !strings.ContainsAny(out, "▀▄█") || !strings.Contains(out, "012345") || s.requestCalls != 1 {
			t.Fatalf("request out=%q err=%v", out, e)
		}
	})
}

func TestDeviceCommands_HostileLabelsCannotRestyleTheTerminal(t *testing.T) {
	hostile := "\x1b[31mlaptop\x1b[0m\r\nforged line"
	s := &deviceCommandStub{list: &pb.ListRosterDevicesResponse{OwnDeviceId: "self", MembershipStatus: "member", Devices: []*pb.RosterDevice{{DeviceId: "self", Fingerprint: "ABCD-EFGH-IJKL-MNOP", Label: hostile, Kind: hostile, IsActive: true}}}}
	out, e := executeDevices(s, "", "list")
	if e != nil || strings.ContainsAny(out, "\x1b\r") || strings.Contains(out, "\nforged line") {
		t.Fatalf("list printed the label raw: %q %v", out, e)
	}
	if !strings.Contains(out, "laptop") {
		t.Fatalf("list lost the label's text: %q", out)
	}
}

func TestDeviceListHostedServiceLabel_DeviceRoster_AC288601(t *testing.T) {
	s := &deviceCommandStub{
		list: &pb.ListRosterDevicesResponse{
			OwnDeviceId:      "self",
			MembershipStatus: "member",
			HasRecoveryKey:   true,
			Devices: []*pb.RosterDevice{
				{DeviceId: "self", Kind: string(deviceroster.DeviceKindDaemon), Label: "laptop", Fingerprint: "AAAA-BBBB-CCCC-DDDD", IsActive: true},
				{DeviceId: "web-1", Kind: string(deviceroster.DeviceKindBrowser), Label: "Chrome", Fingerprint: "EEEE-FFFF-2222-3333", IsActive: true},
				{DeviceId: "gw-1", Kind: string(deviceroster.DeviceKindHostedService), Label: "Bossanova hosted MCP gateway", Fingerprint: "WXYZ-2345-6789-ABCD", IsActive: true},
			},
		},
	}

	out, err := executeDevices(s, "", "list")
	if err != nil {
		t.Fatalf("list failed: %v", err)
	}
	var sawDaemon, sawBrowser, sawGateway bool
	for line := range strings.SplitSeq(out, "\n") {
		switch {
		case strings.HasPrefix(line, "self "):
			sawDaemon = true
			if !strings.Contains(line, "daemon") || strings.Contains(line, deviceroster.HostedServiceListLabel) {
				t.Fatalf("daemon row unexpected: %q", line)
			}
		case strings.HasPrefix(line, "web-1 "):
			sawBrowser = true
			if !strings.Contains(line, "browser") || strings.Contains(line, deviceroster.HostedServiceListLabel) {
				t.Fatalf("browser row unexpected: %q", line)
			}
		case strings.HasPrefix(line, "gw-1 "):
			sawGateway = true
			if !strings.Contains(line, deviceroster.HostedServiceListLabel) {
				t.Fatalf("hosted-service row missing %q: %q", deviceroster.HostedServiceListLabel, line)
			}
		}
	}
	if !sawDaemon || !sawBrowser || !sawGateway {
		t.Fatalf("missing rows (daemon=%t browser=%t gateway=%t) in:\n%s", sawDaemon, sawBrowser, sawGateway, out)
	}

	jsonOut, err := executeDevices(s, "", "list", "--json")
	if err != nil {
		t.Fatalf("list --json failed: %v", err)
	}
	var payload struct {
		Devices []struct {
			DeviceID string `json:"device_id"`
			Kind     string `json:"kind"`
		} `json:"devices"`
	}
	if err := json.Unmarshal([]byte(jsonOut), &payload); err != nil {
		t.Fatalf("unmarshal json: %v (%q)", err, jsonOut)
	}
	if len(payload.Devices) != 3 || payload.Devices[2].Kind != string(deviceroster.DeviceKindHostedService) {
		t.Fatalf("list --json altered hosted-service kind: %+v", payload.Devices)
	}
}

func TestDeviceApproveHostedServiceRequiresOutOfBandScan(t *testing.T) {
	encoded, err := deviceroster.EncodeJoinPayload(deviceroster.JoinPayload{
		RequestID:  "req-gw",
		DeviceKind: deviceroster.DeviceKindHostedService,
		SigningPub: bytes.Repeat([]byte{0x11}, 32),
		SealingPub: bytes.Repeat([]byte{0x22}, 32),
		Label:      "Bossanova hosted MCP gateway",
	})
	if err != nil {
		t.Fatal(err)
	}
	pending := &pb.ListLocalDeviceJoinRequestsResponse{
		JoinRequests: []*pb.LocalDeviceJoinRequest{{Id: "req-gw", RequesterPayload: encoded}},
	}

	// Approving a hosted service without --scan must fail and never echo bosso's payload.
	sNoScan := &deviceCommandStub{pending: pending}
	out, err := executeDevices(sNoScan, "y\n", "approve", "req-gw")
	if err == nil {
		t.Fatalf("approve hosted service without --scan succeeded (out=%q), want error", out)
	}
	if sNoScan.beginCalls != 0 || sNoScan.confirm != nil {
		t.Fatalf("approve without --scan called begin=%d confirm=%+v, want neither", sNoScan.beginCalls, sNoScan.confirm)
	}

	// --yes without --scan is rejected before contacting the relay.
	sYes := &deviceCommandStub{pending: pending}
	if _, err := executeDevices(sYes, "", "approve", "req-gw", "--yes"); err == nil {
		t.Fatal("approve hosted service --yes without --scan succeeded, want error")
	}
	if sYes.pendingCalls != 0 || sYes.confirm != nil {
		t.Fatalf("approve --yes without --scan contacted relay or confirmed: pendingCalls=%d confirm=%+v", sYes.pendingCalls, sYes.confirm)
	}

	// --scan interactively displays the hosted-service plaintext warning and fingerprint, then confirms with the user's scanned payload.
	sScanInteractive := &deviceCommandStub{pending: pending}
	out, err = executeDevices(sScanInteractive, "y\n", "approve", "req-gw", "--scan", encoded)
	if err != nil {
		t.Fatalf("approve hosted service --scan interactive: %v (out=%q)", err, out)
	}
	if sScanInteractive.beginCalls != 0 || sScanInteractive.pendingCalls != 0 {
		t.Fatalf("approve --scan contacted relay or began SAS: pendingCalls=%d beginCalls=%d", sScanInteractive.pendingCalls, sScanInteractive.beginCalls)
	}
	if sScanInteractive.confirm == nil || sScanInteractive.confirm.GetId() != "req-gw" || sScanInteractive.confirm.GetScannedPayload() != encoded {
		t.Fatalf("confirm = %+v, want req-gw with user-supplied scanned payload", sScanInteractive.confirm)
	}
	if !strings.Contains(out, deviceroster.HostedServiceListLabel) || !strings.Contains(out, "Fingerprint: ") {
		t.Fatalf("output missing hosted-service label or fingerprint: %q", out)
	}

	// Declining the plaintext confirmation on --scan aborts approval.
	sDecline := &deviceCommandStub{pending: pending}
	if _, err := executeDevices(sDecline, "n\n", "approve", "req-gw", "--scan", encoded); err == nil || sDecline.confirm != nil {
		t.Fatalf("declined hosted service --scan approval: err=%v confirm=%+v", err, sDecline.confirm)
	}

	// --scan --yes approves non-interactively with the user-supplied scanned payload.
	sScanYes := &deviceCommandStub{pending: pending}
	if _, err := executeDevices(sScanYes, "", "approve", "req-gw", "--scan", encoded, "--yes"); err != nil {
		t.Fatalf("approve hosted service --scan --yes: %v", err)
	}
	if sScanYes.pendingCalls != 0 || sScanYes.confirm == nil || sScanYes.confirm.GetScannedPayload() != encoded {
		t.Fatalf("confirm --scan --yes = %+v (pendingCalls=%d), want scanned payload without relay lookup", sScanYes.confirm, sScanYes.pendingCalls)
	}

	daemonDown := rpcerr.New(rpcerr.Unavailable, errors.New("daemon unreachable"))
	sErr := &deviceCommandStub{pendingErr: daemonDown}
	if _, err := executeDevices(sErr, "y\n", "approve", "req-gw"); !errors.Is(err, daemonDown) {
		t.Fatalf("interactive approve on daemon failure = %v, want %v", err, daemonDown)
	}
}
