package bossmcp

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type fakeMachineBackend struct {
	Backend
	removed                 []string
	statusErr, connectedErr error
}

func (f *fakeMachineBackend) GetCloudAccessStatus(context.Context) (*pb.CloudAccessStatus, error) {
	if f.statusErr != nil {
		return nil, f.statusErr
	}
	return &pb.CloudAccessStatus{Daemons: []*pb.OrganizationDaemon{{DaemonId: "d-offline", Hostname: "attic"}}}, nil
}

func (f *fakeMachineBackend) ListDaemons(context.Context, string) ([]*pb.DaemonInfo, error) {
	if f.connectedErr != nil {
		return nil, f.connectedErr
	}
	return []*pb.DaemonInfo{{DaemonId: "d-live", Hostname: "desk"}}, nil
}

func (f *fakeMachineBackend) RemoveDaemon(_ context.Context, id string) error {
	f.removed = append(f.removed, id)
	return nil
}

func TestRemoveDaemonTool(t *testing.T) {
	t.Parallel()

	backend := &fakeMachineBackend{Backend: &fakeBackend{}}
	session := newConnectedClient(t, backend, Options{IncludeHostedTools: true, Only: map[string]bool{"remove_daemon": true}})
	call := func(args map[string]any) (string, bool) {
		res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "remove_daemon", Arguments: args})
		if err != nil {
			t.Fatalf("call remove_daemon: %v", err)
		}
		return res.Content[0].(*mcp.TextContent).Text, res.IsError
	}

	if text, isError := call(map[string]any{"machine": "attic"}); !isError || !strings.Contains(text, "confirm") || len(backend.removed) != 0 {
		t.Fatalf("without confirm: %q isError=%t removed=%v", text, isError, backend.removed)
	}
	if text, isError := call(map[string]any{"machine": "laptop", "confirm": true}); !isError || !strings.Contains(text, "attic (d-offline)") || len(backend.removed) != 0 {
		t.Fatalf("unknown machine: %q isError=%t removed=%v", text, isError, backend.removed)
	}
	if text, isError := call(map[string]any{"machine": "attic", "confirm": true}); isError {
		t.Fatalf("remove attic: %q", text)
	}
	if len(backend.removed) != 1 || backend.removed[0] != "d-offline" {
		t.Fatalf("removed = %v, want [d-offline]", backend.removed)
	}
}

func TestRemoveDaemonToolWithAListUnread(t *testing.T) {
	t.Parallel()

	down := errors.New("cloud down")
	for _, tc := range []struct {
		name                    string
		statusErr, connectedErr error
		machine, wantText       string
		wantRemoved             []string
		wantIsError             bool
	}{
		{name: "no status", statusErr: down, machine: "desk", wantText: "offline machines", wantRemoved: []string{"d-live"}},
		{name: "no connected list", connectedErr: down, machine: "attic", wantText: "connected machines", wantRemoved: []string{"d-offline"}},
		{name: "not in what was read", statusErr: down, machine: "attic", wantText: "could not be read", wantIsError: true},
		{name: "neither", statusErr: down, connectedErr: down, machine: "desk", wantText: "list your machines", wantIsError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			backend := &fakeMachineBackend{Backend: &fakeBackend{}, statusErr: tc.statusErr, connectedErr: tc.connectedErr}
			session := newConnectedClient(t, backend, Options{IncludeHostedTools: true, Only: map[string]bool{"remove_daemon": true}})
			res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "remove_daemon", Arguments: map[string]any{"machine": tc.machine, "confirm": true}})
			if err != nil {
				t.Fatalf("call remove_daemon: %v", err)
			}
			if text := res.Content[0].(*mcp.TextContent).Text; res.IsError != tc.wantIsError || !strings.Contains(text, tc.wantText) {
				t.Errorf("result %q isError=%t, want %q isError=%t", text, res.IsError, tc.wantText, tc.wantIsError)
			}
			if !slices.Equal(backend.removed, tc.wantRemoved) {
				t.Errorf("removed %v, want %v", backend.removed, tc.wantRemoved)
			}
		})
	}
}

func TestRemoveDaemonToolIsHostedOnly(t *testing.T) {
	t.Parallel()

	for name, opts := range map[string]Options{
		"local":     {},
		"read only": {IncludeHostedTools: true, ReadOnly: true},
	} {
		session := newConnectedClient(t, &fakeMachineBackend{Backend: &fakeBackend{}}, opts)
		tools, err := session.ListTools(t.Context(), nil)
		if err != nil {
			t.Fatalf("list tools: %v", err)
		}
		for _, tool := range tools.Tools {
			if tool.Name == "remove_daemon" {
				t.Errorf("%s server lists remove_daemon", name)
			}
		}
	}
}
