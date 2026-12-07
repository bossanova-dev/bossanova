package viewer

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type viewerCommandStub struct{ revoked string }

func (*viewerCommandStub) ListRosterDevices(context.Context) (*pb.ListRosterDevicesResponse, error) {
	return &pb.ListRosterDevicesResponse{OwnDeviceId: "roster-self", MembershipStatus: "member", HasRecoveryKey: true, Devices: []*pb.RosterDevice{{DeviceId: "roster-browser", Fingerprint: "ABCD", IsActive: true}}}, nil
}
func TestViewerDeprecatedMutations_TerminalEncryption_AC285701(t *testing.T) {
	for _, action := range []string{"approve"} {
		t.Run(action, func(t *testing.T) {
			called := false
			cmd := New(func(*cobra.Command) (Client, error) { called = true; return &viewerCommandStub{}, nil })
			cmd.SetArgs([]string{action, "device"})
			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), "boss devices "+action) || called {
				t.Fatalf("err=%v connected=%t", err, called)
			}
		})
	}
}

func (s *viewerCommandStub) GetViewerDeviceStatus(context.Context) (*pb.GetViewerDeviceStatusResponse, error) {
	return &pb.GetViewerDeviceStatusResponse{IsAvailable: true, DaemonFingerprint: "ABCD"}, nil
}
func (s *viewerCommandStub) ListViewerDevices(context.Context) (*pb.ListLocalViewerDevicesResponse, error) {
	return &pb.ListLocalViewerDevicesResponse{Devices: []*pb.LocalViewerDevice{{ViewerDeviceId: "legacy-browser", IsApproved: true}}}, nil
}
func (s *viewerCommandStub) RevokeViewerDevice(_ context.Context, req *pb.RevokeViewerDeviceRequest) error {
	s.revoked = req.ViewerDeviceId
	return nil
}
func TestViewerLocalInspectionAndRevocation(t *testing.T) {
	for _, action := range []string{"list", "ls", "status", "revoke"} {
		t.Run(action, func(t *testing.T) {
			client := &viewerCommandStub{}
			cmd := New(func(*cobra.Command) (Client, error) { return client, nil })
			var out bytes.Buffer
			cmd.SetOut(&out)
			args := []string{action}
			if action == "revoke" {
				args = append(args, "legacy-browser")
			}
			cmd.SetArgs(args)
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			switch action {
			case "status":
				if !strings.Contains(out.String(), "ABCD") {
					t.Fatal(out.String())
				}
			case "revoke":
				if client.revoked != "legacy-browser" {
					t.Fatal("local pin was not revoked")
				}
			default:
				if !strings.Contains(out.String(), "legacy-browser") {
					t.Fatal(out.String())
				}
			}
		})
	}
}

type viewerPinsStub struct {
	viewerCommandStub
	pins []*pb.LocalViewerDevice
}

func (s *viewerPinsStub) ListViewerDevices(context.Context) (*pb.ListLocalViewerDevicesResponse, error) {
	return &pb.ListLocalViewerDevicesResponse{Devices: s.pins}, nil
}

func runViewerList(t *testing.T, pins []*pb.LocalViewerDevice, args ...string) string {
	t.Helper()
	cmd := New(func(*cobra.Command) (Client, error) { return &viewerPinsStub{pins: pins}, nil })
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(append([]string{"list"}, args...))
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestViewerListJSONKeepsStableSchema(t *testing.T) {
	approvedAt := time.Date(2026, 3, 4, 5, 6, 7, 0, time.FixedZone("JST", 9*3600))
	pins := []*pb.LocalViewerDevice{
		{ViewerDeviceId: "pending-browser", Label: "Laptop"},
		{ViewerDeviceId: "approved-browser", Label: "Phone", Fingerprint: "ABCD", HasSigningKey: true, IsApproved: true, ApprovedAt: timestamppb.New(approvedAt)},
	}
	var got []map[string]any
	if err := json.Unmarshal([]byte(runViewerList(t, pins, "--json")), &got); err != nil {
		t.Fatal(err)
	}
	want := []map[string]any{
		{"viewer_device_id": "pending-browser", "label": "Laptop", "fingerprint": "", "has_signing_key": false, "is_approved": false, "approved_at": ""},
		{"viewer_device_id": "approved-browser", "label": "Phone", "fingerprint": "ABCD", "has_signing_key": true, "is_approved": true, "approved_at": "2026-03-03T20:06:07Z"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if out := strings.TrimSpace(runViewerList(t, nil, "--json")); out != "[]" {
		t.Fatalf("empty list = %q, want []", out)
	}
}

func TestViewerListWithoutJSONPrintsTable(t *testing.T) {
	out := runViewerList(t, []*pb.LocalViewerDevice{{ViewerDeviceId: "legacy\u202ebrowser", IsApproved: true}})
	if !strings.HasPrefix(out, "VIEWER DEVICE ID") || !strings.Contains(out, "legacy browser") || json.Valid([]byte(out)) {
		t.Fatalf("table output = %q", out)
	}
}
