package bossmcp

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type repoMoveFakeBackend struct {
	*fakeBackend
	gotID, gotPath string
}

func (r *repoMoveFakeBackend) MoveRepo(_ context.Context, id, localPath string) (*pb.MoveRepoResponse, error) {
	r.gotID, r.gotPath = id, localPath
	return &pb.MoveRepoResponse{
		Repo:                  &pb.Repo{Id: id, LocalPath: localPath, LinearApiKey: "lin_api_secret"},
		PreviousLocalPath:     "/old/widget",
		RepairedWorktreePaths: []string{"/wt/one"},
	}, nil
}

func TestMoveRepoTool_Repos_AC298401(t *testing.T) {
	if !slices.Contains(WriteToolNames(), "move_repo") || slices.Contains(ReadOnlyToolNames(), "move_repo") {
		t.Fatal("move_repo must be a write tool")
	}

	t.Run("forwards to a local backend and redacts the repo's keys", func(t *testing.T) {
		backend := &repoMoveFakeBackend{fakeBackend: &fakeBackend{}}
		cs := newConnectedClient(t, backend, Options{})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "move_repo",
			Arguments: map[string]any{"id": "repo-1", "local_path": "/new/widget"},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if res.IsError {
			t.Fatalf("unexpected tool error: %s", textOf(t, res))
		}
		if backend.gotID != "repo-1" || backend.gotPath != "/new/widget" {
			t.Fatalf("forwarded id=%q path=%q, want repo-1 and /new/widget", backend.gotID, backend.gotPath)
		}
		text := textOf(t, res)
		if strings.Contains(text, "lin_api_secret") {
			t.Fatalf("output leaks the repo's Linear key:\n%s", text)
		}
		var out pb.MoveRepoResponse
		if err := json.Unmarshal([]byte(text), &out); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if out.GetPreviousLocalPath() != "/old/widget" || out.GetRepo().GetLocalPath() != "/new/widget" || len(out.GetRepairedWorktreePaths()) != 1 {
			t.Fatalf("payload = %+v, want the move report", &out)
		}
	})

	t.Run("a backend without the method refuses", func(t *testing.T) {
		cs := newConnectedClient(t, &fakeBackend{}, Options{})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "move_repo",
			Arguments: map[string]any{"id": "repo-1", "local_path": "/new/widget"},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if !res.IsError || !strings.Contains(textOf(t, res), errRepoMoveUnsupported.Error()) {
			t.Fatalf("result = (isError=%v, text=%q), want the local-only refusal", res.IsError, textOf(t, res))
		}
	})
}
