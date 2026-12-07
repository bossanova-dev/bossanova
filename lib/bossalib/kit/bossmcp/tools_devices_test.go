package bossmcp

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type deviceToolBackend struct {
	Backend
	join *pb.LocalDeviceJoinRequest
}

func (b *deviceToolBackend) ListRosterDevices(context.Context) (*pb.ListRosterDevicesResponse, error) {
	return &pb.ListRosterDevicesResponse{}, nil
}

func (b *deviceToolBackend) DeviceApprovalOrigin(context.Context) (string, error) {
	return "https://app.bossanova.dev", nil
}

func (b *deviceToolBackend) RequestDeviceJoin(context.Context, *pb.RequestDeviceJoinRequest) (*pb.RequestDeviceJoinResponse, error) {
	return &pb.RequestDeviceJoinResponse{JoinRequest: b.join}, nil
}

func (b *deviceToolBackend) GetDeviceJoinRequest(context.Context, *pb.GetLocalDeviceJoinRequestRequest) (*pb.GetLocalDeviceJoinRequestResponse, error) {
	return &pb.GetLocalDeviceJoinRequestResponse{JoinRequest: b.join}, nil
}

func TestDeviceToolsMissingCapability(t *testing.T) {
	cs := newConnectedClient(t, &fakeBackend{}, Options{})
	for _, name := range []string{"list_devices", "request_device_approval"} {
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: map[string]any{}})
		if err != nil || !res.IsError {
			t.Fatalf("%s did not refuse unsupported backend: %v, %+v", name, err, res)
		}
	}
}

func TestDeviceApprovalRejectsIncompleteStatus(t *testing.T) {
	for _, join := range []*pb.LocalDeviceJoinRequest{nil, {Id: "request"}, {Id: "other", RequesterPayload: "payload", ExpiresAt: timestamppb.Now()}} {
		cs := newConnectedClient(t, &deviceToolBackend{join: join}, Options{})
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "request_device_approval", Arguments: map[string]any{"request_id": "request"}})
		if err != nil || !res.IsError {
			t.Fatalf("accepted invalid join status: %v, %+v", err, res)
		}
	}
}

func TestDeviceToolReadOnlySurface(t *testing.T) {
	names := listedToolNames(t, Options{ReadOnly: true})
	if !names["list_devices"] || names["request_device_approval"] {
		t.Fatalf("read-only device tools: %v", names)
	}
}

func TestDeviceApprovalURL(t *testing.T) {
	for _, tc := range []struct {
		origin, want string
		valid        bool
	}{
		{"https://app.bossanova.dev", "https://app.bossanova.dev/devices/approve#payload", true},
		{"http://user:pass@localhost:8080/old?q=old#old", "http://localhost:8080/devices/approve#payload", true},
		{"relative", "", false}, {"file:///tmp/cloud", "", false},
	} {
		got, err := deviceApprovalURL(tc.origin, "payload")
		if (err == nil) != tc.valid || got != tc.want {
			t.Errorf("origin %q: %q, %v", tc.origin, got, err)
		}
	}
}
