package bossmcp

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

var errRepoMoveUnsupported = errors.New("moving a repository is only available on a local daemon")

// MoveRepoArgs is the typed argument struct for move_repo.
type MoveRepoArgs struct {
	ID        string `json:"id" jsonschema:"the repo id"`
	LocalPath string `json:"local_path" jsonschema:"absolute checkout path"`
}

func registerRepoMoveTool(server *mcp.Server, backend Backend, opts Options) {
	addTool(server, opts, &mcp.Tool{
		Name:        "move_repo",
		Description: "Re-point a repo at a checkout of the same origin at a new path, keeping its ID and sessions; repairs worktree git links. Idempotent. Local only.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args MoveRepoArgs) (*mcp.CallToolResult, any, error) {
		mb, ok := backend.(RepoMoveBackend)
		if !ok {
			return errorResult(errRepoMoveUnsupported), nil, nil
		}
		out, err := mb.MoveRepo(ctx, args.ID, args.LocalPath)
		if err != nil {
			return errorResult(err), nil, nil
		}
		if out == nil {
			out = &pb.MoveRepoResponse{}
		}
		out.Repo = redactRepo(out.Repo)
		r, err := jsonResult(out)
		return r, nil, err
	})
}
