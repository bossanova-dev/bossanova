package socketbackend

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/bossmcp"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type rosterToolDaemon struct {
	bossanovav1connect.UnimplementedDaemonServiceHandler
	err    error
	origin string
}

func (d *rosterToolDaemon) GetAuthState(context.Context, *connect.Request[pb.GetAuthStateRequest]) (*connect.Response[pb.GetAuthStateResponse], error) {
	return connect.NewResponse(&pb.GetAuthStateResponse{UpstreamOrigin: d.origin}), nil
}

func (d *rosterToolDaemon) ListRosterDevices(context.Context, *connect.Request[pb.ListRosterDevicesRequest]) (*connect.Response[pb.ListRosterDevicesResponse], error) {
	if d.err != nil {
		return nil, d.err
	}
	return connect.NewResponse(&pb.ListRosterDevicesResponse{
		Devices:     []*pb.RosterDevice{{DeviceId: "dev_roster", Fingerprint: "AAAA-BBBB-CCCC-DDDD", IsActive: true}},
		OwnDeviceId: "dev_roster", OwnFingerprint: "OWNF-INGE-RPRI-NTOW", MembershipStatus: "member", HasRecoveryKey: true,
	}), nil
}

func (d *rosterToolDaemon) RequestDeviceJoin(_ context.Context, r *connect.Request[pb.RequestDeviceJoinRequest]) (*connect.Response[pb.RequestDeviceJoinResponse], error) {
	if d.err != nil {
		return nil, d.err
	}
	if r.Msg.Label != "this machine" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("unexpected label"))
	}
	return connect.NewResponse(&pb.RequestDeviceJoinResponse{JoinRequest: rosterToolJoin("pending", "")}), nil
}

func (d *rosterToolDaemon) GetDeviceJoinRequest(_ context.Context, r *connect.Request[pb.GetLocalDeviceJoinRequestRequest]) (*connect.Response[pb.GetLocalDeviceJoinRequestResponse], error) {
	if d.err != nil {
		return nil, d.err
	}
	if r.Msg.Id != "request-1" {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("unknown request"))
	}
	return connect.NewResponse(&pb.GetLocalDeviceJoinRequestResponse{JoinRequest: rosterToolJoin("comparing", "012345")}), nil
}

func rosterToolJoin(state, code string) *pb.LocalDeviceJoinRequest {
	return &pb.LocalDeviceJoinRequest{Id: "request-1", RequesterPayload: "public-payload", State: state, Code: code, ExpiresAt: timestamppb.New(time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))}
}

func rosterToolClient(t *testing.T, daemon *rosterToolDaemon) *mcp.ClientSession {
	t.Helper()
	socketPath := shortSocketPath(t)
	serveFakeDaemonAt(t, daemon, socketPath)
	backend, err := New(socketPath)
	if err != nil {
		t.Fatal(err)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "device-test", Version: "test"}, nil)
	bossmcp.RegisterTools(server, backend, bossmcp.Options{})
	ct, st := mcp.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "device-client", Version: "test"}, nil)
	cs, err := client.Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func TestDeviceToolsThroughLocalDaemon_McpServer_AC285402(t *testing.T) {
	t.Setenv("BOSS_CLOUD_RETURN_URL", "https://cloud.example.test/old?query=gone#old")
	cs := rosterToolClient(t, &rosterToolDaemon{})
	cases := []struct {
		name string
		args map[string]any
		want map[string]any
	}{
		{"list_devices", map[string]any{}, map[string]any{"own_device_id": "dev_roster", "own_fingerprint": "OWNF-INGE-RPRI-NTOW", "membership_status": "member", "has_recovery_key": true}},
		{"request_device_approval", map[string]any{"label": "this machine"}, map[string]any{"request_id": "request-1", "expires_at": "2026-12-05T12:00:00Z", "approve_url": "https://cloud.example.test/devices/approve#public-payload", "state": "pending"}},
		{"request_device_approval", map[string]any{"request_id": "request-1"}, map[string]any{"request_id": "request-1", "code": "012345", "state": "comparing"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: tc.name, Arguments: tc.args})
			if err != nil || res.IsError {
				t.Fatalf("call: %v, %+v", err, res)
			}
			var got map[string]any
			if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &got); err != nil {
				t.Fatal(err)
			}
			for field, want := range tc.want {
				if got[field] != want {
					t.Errorf("%s = %v, want %v", field, got[field], want)
				}
			}
			if tc.name == "list_devices" {
				devices := got["devices"].([]any)
				if len(devices) != 1 || devices[0].(map[string]any)["fingerprint"] != "AAAA-BBBB-CCCC-DDDD" {
					t.Fatalf("roster: %v", devices)
				}
			}
		})
	}
}

func TestDeviceToolsSurfaceDaemonErrors(t *testing.T) {
	cs := rosterToolClient(t, &rosterToolDaemon{err: connect.NewError(connect.CodeUnavailable, errors.New("roster offline"))})
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"list_devices", map[string]any{}}, {"request_device_approval", map[string]any{}}, {"request_device_approval", map[string]any{"request_id": "request-1"}},
	} {
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: tc.name, Arguments: tc.args})
		if err != nil || !res.IsError {
			t.Fatalf("%s did not surface daemon refusal: %v, %+v", tc.name, err, res)
		}
	}
}

func TestDeviceApprovalUsesDaemonCloud(t *testing.T) {
	t.Setenv("BOSS_CLOUD_RETURN_URL", "")
	for _, tc := range []struct{ origin, want string }{
		{"https://orchestrator.bossanova.dev", "https://app.bossanova.dev/devices/approve#public-payload"},
		{"https://orchestrator-staging.bossanova.dev", "https://app-staging.bossanova.dev/devices/approve#public-payload"},
	} {
		t.Run(tc.origin, func(t *testing.T) {
			cs := rosterToolClient(t, &rosterToolDaemon{origin: tc.origin})
			for _, args := range []map[string]any{{"label": "this machine"}, {"request_id": "request-1"}} {
				res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "request_device_approval", Arguments: args})
				if err != nil || res.IsError {
					t.Fatalf("call: %v, %+v", err, res)
				}
				var got map[string]any
				if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &got); err != nil {
					t.Fatal(err)
				}
				if got["approve_url"] != tc.want {
					t.Errorf("approval URL = %v, want %s", got["approve_url"], tc.want)
				}
			}
		})
	}
}
