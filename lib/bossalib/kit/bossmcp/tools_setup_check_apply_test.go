package bossmcp

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type setupApplyBackendFake struct {
	*fakeBackend
	response              *pb.ApplySetupCheckResponse
	checkID, repoID, path string
}

func (b *setupApplyBackendFake) ApplySetupCheck(_ context.Context, checkID, repoID, path string) (*pb.ApplySetupCheckResponse, error) {
	b.checkID, b.repoID, b.path = checkID, repoID, path
	return b.response, nil
}

func TestApplySetupCheckTool_McpServer_AC272601(t *testing.T) {
	backend := &setupApplyBackendFake{fakeBackend: &fakeBackend{}, response: &pb.ApplySetupCheckResponse{Outcome: pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_ALREADY_OK, Check: &pb.SetupCheck{Id: "repo-registered", Status: pb.SetupCheckStatus_SETUP_CHECK_STATUS_OK}, RepoId: "r"}}
	client := newConnectedClient(t, backend, Options{})
	list, err := client.ListTools(t.Context(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	var tool *mcp.Tool
	for _, candidate := range list.Tools {
		if candidate.Name == "apply_setup_check" {
			tool = candidate
		}
	}
	if tool == nil {
		t.Fatal("apply_setup_check is absent")
	}
	if tool.Annotations == nil || tool.Annotations.ReadOnlyHint || !tool.Annotations.IdempotentHint || tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint {
		t.Fatalf("annotations=%+v", tool.Annotations)
	}
	result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "apply_setup_check", Arguments: map[string]any{"check_id": "repo-registered", "repo_id": "r", "workspace_path": ""}})
	if err != nil {
		t.Fatal(err)
	}
	if backend.checkID != "repo-registered" || backend.repoID != "r" || backend.path != "" {
		t.Fatalf("arguments: %q %q %q", backend.checkID, backend.repoID, backend.path)
	}
	expected, err := MarshalSetupCheckApply(backend.response)
	if err != nil {
		t.Fatal(err)
	}
	got := result.Content[0].(*mcp.TextContent).Text
	if got != string(expected) || !strings.Contains(got, "SETUP_CHECK_APPLY_OUTCOME_ALREADY_OK") {
		t.Fatalf("JSON = %q want %q", got, expected)
	}
	for range 10 {
		again, err := MarshalSetupCheckApply(backend.response)
		if err != nil || string(again) != got {
			t.Fatalf("JSON is unstable: %s %v", again, err)
		}
	}
	readonly := newConnectedClient(t, backend, Options{ReadOnly: true})
	tools, err := readonly.ListTools(t.Context(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range tools.Tools {
		if candidate.Name == "apply_setup_check" {
			t.Fatal("mutating apply exposed read-only")
		}
	}
}
