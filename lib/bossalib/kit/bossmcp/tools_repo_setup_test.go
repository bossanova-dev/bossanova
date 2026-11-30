package bossmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type repoSetupFakeBackend struct {
	*fakeBackend
	getRepoSetup func(ctx context.Context, repoID string) (*pb.GetRepoSetupResponse, error)
}

func (r *repoSetupFakeBackend) GetRepoSetup(ctx context.Context, repoID string) (*pb.GetRepoSetupResponse, error) {
	return r.getRepoSetup(ctx, repoID)
}

func TestGetRepoSetupTool_McpServer_AC267901(t *testing.T) {
	t.Parallel()

	t.Run("registered read-only with ReadOnlyHint and present in ReadOnlyToolNames", func(t *testing.T) {
		if !slices.Contains(ReadOnlyToolNames(), "get_repo_setup") {
			t.Fatal("get_repo_setup missing from ReadOnlyToolNames()")
		}
		cs := newConnectedClient(t, &fakeBackend{}, Options{ReadOnly: true})
		res, err := cs.ListTools(context.Background(), &mcp.ListToolsParams{})
		if err != nil {
			t.Fatalf("ListTools: %v", err)
		}
		var found *mcp.Tool
		for _, tool := range res.Tools {
			if tool.Name == "get_repo_setup" {
				found = tool
				break
			}
		}
		if found == nil {
			t.Fatal("get_repo_setup not registered under Options{ReadOnly: true}")
		}
		if found.Annotations == nil || !found.Annotations.ReadOnlyHint {
			t.Fatalf("get_repo_setup annotations = %+v, want ReadOnlyHint=true", found.Annotations)
		}
	})

	t.Run("rejects missing or blank repo_id without calling backend", func(t *testing.T) {
		called := false
		backend := &repoSetupFakeBackend{
			fakeBackend: &fakeBackend{},
			getRepoSetup: func(_ context.Context, _ string) (*pb.GetRepoSetupResponse, error) {
				called = true
				return &pb.GetRepoSetupResponse{}, nil
			},
		}
		cs := newConnectedClient(t, backend, Options{ReadOnly: true})

		if res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "get_repo_setup",
			Arguments: map[string]any{},
		}); err == nil && (res == nil || !res.IsError) {
			t.Fatalf("missing repo_id succeeded unexpectedly: %+v", res)
		}

		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "get_repo_setup",
			Arguments: map[string]any{"repo_id": "   "},
		})
		if err != nil {
			t.Fatalf("CallTool blank repo_id: %v", err)
		}
		if !res.IsError || !strings.Contains(textOf(t, res), "repo_id is required") {
			t.Fatalf("blank repo_id result = (isError=%v, text=%q), want repo_id is required", res.IsError, textOf(t, res))
		}
		if called {
			t.Fatal("backend should not be called when repo_id is missing or blank")
		}
	})

	t.Run("forwards repo_id and marshals fields, values, sources and error_message identically to CLI JSON", func(t *testing.T) {
		resp := &pb.GetRepoSetupResponse{
			Fields: []*pb.RepoSetupField{
				{
					Key:    "tracker",
					Value:  "linear",
					Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_SKILLS_CONFIG,
				},
				{
					Key:    "command_test",
					Value:  "go test ./... && make lint",
					Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_DETECTED,
				},
				{
					Key:          "proof_publisher",
					Value:        "",
					Source:       pb.RepoSetupSource_REPO_SETUP_SOURCE_UNSPECIFIED,
					ErrorMessage: "node not found on PATH",
				},
				{
					Key:    "stages",
					Value:  "plan,build,verify",
					Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_CRON_JOBS,
				},
				{
					Key:    "is_trusted",
					Value:  "false",
					Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS,
				},
			},
		}

		var gotRepoID string
		backend := &repoSetupFakeBackend{
			fakeBackend: &fakeBackend{},
			getRepoSetup: func(_ context.Context, repoID string) (*pb.GetRepoSetupResponse, error) {
				gotRepoID = repoID
				return resp, nil
			},
		}

		cs := newConnectedClient(t, backend, Options{ReadOnly: true})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "get_repo_setup",
			Arguments: map[string]any{"repo_id": "repo-42"},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if res.IsError {
			t.Fatalf("unexpected tool error: %s", textOf(t, res))
		}
		if gotRepoID != "repo-42" {
			t.Fatalf("repo_id forwarded = %q, want %q", gotRepoID, "repo-42")
		}

		gotText := textOf(t, res)
		wantBytes, err := marshalRepoSetup(resp)
		if err != nil {
			t.Fatalf("marshalRepoSetup: %v", err)
		}
		if !bytes.HasSuffix(wantBytes, []byte("\n")) {
			t.Fatalf("marshalRepoSetup output must end with newline, got %q", wantBytes)
		}
		if gotText != string(wantBytes) {
			t.Fatalf("MCP tool output differs from marshalRepoSetup:\ngot:\n%s\nwant:\n%s", gotText, wantBytes)
		}
		// Repeated marshaling must be deterministic (no protojson random whitespace).
		for i := range 20 {
			again, err := marshalRepoSetup(resp)
			if err != nil {
				t.Fatalf("marshalRepoSetup[%d]: %v", i, err)
			}
			if !bytes.Equal(again, wantBytes) {
				t.Fatalf("marshalRepoSetup[%d] diverged:\ngot:\n%s\nwant:\n%s", i, again, wantBytes)
			}
		}
		if !strings.Contains(gotText, `"go test ./... && make lint"`) {
			t.Fatalf("expected unescaped shell command in JSON:\n%s", gotText)
		}

		var payload struct {
			Fields []map[string]any `json:"fields"`
		}
		if err := json.Unmarshal([]byte(gotText), &payload); err != nil {
			t.Fatalf("decode result: %v\n%s", err, gotText)
		}
		if len(payload.Fields) != 5 {
			t.Fatalf("fields len = %d, want 5", len(payload.Fields))
		}
		for i, field := range payload.Fields {
			for _, k := range []string{"key", "value", "source", "error_message"} {
				if _, exists := field[k]; !exists {
					t.Errorf("fields[%d] missing key %q:\n%s", i, k, gotText)
				}
			}
		}
		if payload.Fields[0]["key"] != "tracker" ||
			payload.Fields[0]["value"] != "linear" ||
			payload.Fields[0]["source"] != "REPO_SETUP_SOURCE_SKILLS_CONFIG" ||
			payload.Fields[0]["error_message"] != "" {
			t.Errorf("fields[0] = %#v", payload.Fields[0])
		}
		if payload.Fields[2]["key"] != "proof_publisher" ||
			payload.Fields[2]["value"] != "" ||
			payload.Fields[2]["source"] != "REPO_SETUP_SOURCE_UNSPECIFIED" ||
			payload.Fields[2]["error_message"] != "node not found on PATH" {
			t.Errorf("fields[2] = %#v", payload.Fields[2])
		}
		if payload.Fields[3]["source"] != "REPO_SETUP_SOURCE_CRON_JOBS" ||
			payload.Fields[4]["source"] != "REPO_SETUP_SOURCE_REPO_SETTINGS" {
			t.Errorf("unexpected sources: fields[3]=%#v fields[4]=%#v", payload.Fields[3], payload.Fields[4])
		}
	})

	t.Run("nil response marshals empty fields array", func(t *testing.T) {
		backend := &repoSetupFakeBackend{
			fakeBackend: &fakeBackend{},
			getRepoSetup: func(_ context.Context, _ string) (*pb.GetRepoSetupResponse, error) {
				return nil, nil
			},
		}
		cs := newConnectedClient(t, backend, Options{ReadOnly: true})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "get_repo_setup",
			Arguments: map[string]any{"repo_id": "repo-1"},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if res.IsError {
			t.Fatalf("unexpected tool error: %s", textOf(t, res))
		}
		if !strings.Contains(textOf(t, res), `"fields": []`) {
			t.Fatalf("nil response output = %s, want empty fields array", textOf(t, res))
		}
	})

	t.Run("backend error returns IsError", func(t *testing.T) {
		backend := &repoSetupFakeBackend{
			fakeBackend: &fakeBackend{},
			getRepoSetup: func(_ context.Context, _ string) (*pb.GetRepoSetupResponse, error) {
				return nil, errors.New("repo not found")
			},
		}
		cs := newConnectedClient(t, backend, Options{ReadOnly: true})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "get_repo_setup",
			Arguments: map[string]any{"repo_id": "missing"},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if !res.IsError || !strings.Contains(textOf(t, res), "repo not found") {
			t.Fatalf("result = (isError=%v, text=%q), want error naming repo not found", res.IsError, textOf(t, res))
		}
	})

	t.Run("unsupported backend returns IsError", func(t *testing.T) {
		cs := newConnectedClient(t, &fakeBackend{}, Options{ReadOnly: true})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "get_repo_setup",
			Arguments: map[string]any{"repo_id": "repo-1"},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if !res.IsError || !strings.Contains(textOf(t, res), errRepoSetupUnsupported.Error()) {
			t.Fatalf("result = (isError=%v, text=%q), want unsupported error", res.IsError, textOf(t, res))
		}
	})
}
