package bossmcp

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerSetupPRTool(server *mcp.Server, backend Backend, opts Options) {
	addTool(server, opts, &mcp.Tool{Name: "open_setup_pr", Description: "Open or update a pull request with a repository's live Bossanova setup. Local only.", Annotations: &mcp.ToolAnnotations{DestructiveHint: boolPtr(false), IdempotentHint: true}}, func(ctx context.Context, _ *mcp.CallToolRequest, args RepoIDArgs) (*mcp.CallToolResult, any, error) {
		b, ok := backend.(SetupPRBackend)
		if !ok {
			return errorResult(errors.New("setup PR is not supported by this backend")), nil, nil
		}
		id := strings.TrimSpace(args.RepoID)
		if id == "" {
			return errorResult(errors.New("repo_id is required")), nil, nil
		}
		out, err := b.OpenSetupPR(ctx, id)
		if err != nil {
			return errorResult(err), nil, nil
		}
		data, err := hostedJSON.Marshal(out)
		if err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(data)}}}, nil, nil
	})
}
