package bossmcp

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type OpenSetupPRArgs struct {
	RepoID       string   `json:"repo_id" jsonschema:"the repo id"`
	IncludePaths []string `json:"include_paths,omitempty" jsonschema:"extra checkout files to commit; pass all on every call"`
}

func registerSetupPRTool(server *mcp.Server, backend Backend, opts Options) {
	addTool(server, opts, &mcp.Tool{Name: "open_setup_pr", Description: "Open or update the setup PR with a repo's live setup. Local only.", Annotations: &mcp.ToolAnnotations{DestructiveHint: boolPtr(false), IdempotentHint: true}}, func(ctx context.Context, _ *mcp.CallToolRequest, args OpenSetupPRArgs) (*mcp.CallToolResult, any, error) {
		b, ok := backend.(SetupPRBackend)
		if !ok {
			return errorResult(errors.New("setup PR is not supported by this backend")), nil, nil
		}
		id := strings.TrimSpace(args.RepoID)
		if id == "" {
			return errorResult(errors.New("repo_id is required")), nil, nil
		}
		out, err := b.OpenSetupPR(ctx, id, args.IncludePaths)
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
