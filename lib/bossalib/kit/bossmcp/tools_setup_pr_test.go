package bossmcp

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type setupPRBackendFake struct {
	*fakeBackend
	repoID  string
	include []string
}

func (b *setupPRBackendFake) OpenSetupPR(_ context.Context, id string, include []string) (*pb.OpenSetupPRResponse, error) {
	b.repoID = id
	b.include = include
	return &pb.OpenSetupPRResponse{Outcome: pb.SetupPROutcome_SETUP_PR_OUTCOME_CREATED, PrUrl: "https://github.com/acme/widgets/pull/42"}, nil
}
func TestSetupPR_McpServer_AC271801(t *testing.T) {
	b := &setupPRBackendFake{fakeBackend: &fakeBackend{}}
	cs := newConnectedClient(t, b, Options{})
	registeredTools, err := cs.ListTools(t.Context(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range registeredTools.Tools {
		if tool.Name == "open_setup_pr" {
			a := tool.Annotations
			if a == nil || a.DestructiveHint == nil || *a.DestructiveHint || !a.IdempotentHint || a.ReadOnlyHint {
				t.Fatalf("wrong annotations: %+v", a)
			}
		}
	}
	result, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "open_setup_pr", Arguments: map[string]any{"repo_id": "repo"}})
	if err != nil || result.IsError || b.repoID != "repo" || !strings.Contains(textOf(t, result), "https://github.com/acme/widgets/pull/42") {
		t.Fatalf("result=%+v err=%v repo=%s", result, err, b.repoID)
	}
	if slices.Contains(ReadOnlyToolNames(), "open_setup_pr") || !slices.Contains(WriteToolNames(), "open_setup_pr") {
		t.Fatal("incorrect mutation classification")
	}
	read := newConnectedClient(t, b, Options{ReadOnly: true})
	tools, err := read.ListTools(t.Context(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "open_setup_pr" {
			t.Fatal("mutator available read-only")
		}
	}
}

func TestSetupPRInclude_McpServer_AC268401(t *testing.T) {
	b := &setupPRBackendFake{fakeBackend: &fakeBackend{}}
	cs := newConnectedClient(t, b, Options{})
	result, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "open_setup_pr", Arguments: map[string]any{"repo_id": "repo"}})
	if err != nil || result.IsError || b.include != nil {
		t.Fatalf("absent include_paths forwarded files: result=%+v err=%v include=%v", result, err, b.include)
	}
	result, err = cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "open_setup_pr", Arguments: map[string]any{"repo_id": "repo", "include_paths": []string{"scripts/setup.sh", "docs/serve.md"}}})
	if err != nil || result.IsError || b.repoID != "repo" || !slices.Equal(b.include, []string{"scripts/setup.sh", "docs/serve.md"}) {
		t.Fatalf("include paths not forwarded: result=%+v err=%v include=%v", result, err, b.include)
	}
}
