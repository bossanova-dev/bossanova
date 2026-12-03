package bossmcp

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// ApplySetupCheckArgs selects one check and an optional local repository.
type ApplySetupCheckArgs struct {
	CheckID       string `json:"check_id" jsonschema:"setup check id"`
	RepoID        string `json:"repo_id,omitempty" jsonschema:"registered repo id"`
	WorkspacePath string `json:"workspace_path,omitempty" jsonschema:"local checkout path"`
}

func registerSetupCheckApplyTool(server *mcp.Server, backend Backend, opts Options) {
	addTool(server, opts, &mcp.Tool{Name: "apply_setup_check", Description: "Apply one deterministic host-local setup fix; otherwise return the required action.", Annotations: &mcp.ToolAnnotations{DestructiveHint: boolPtr(false), IdempotentHint: true}}, func(ctx context.Context, _ *mcp.CallToolRequest, args ApplySetupCheckArgs) (*mcp.CallToolResult, any, error) {
		applier, ok := backend.(SetupApplyBackend)
		if !ok {
			return errorResult(errSetupChecksUnsupported), nil, nil
		}
		resp, err := applier.ApplySetupCheck(ctx, args.CheckID, args.RepoID, args.WorkspacePath)
		if err != nil {
			return errorResult(err), nil, nil
		}
		data, err := MarshalSetupCheckApply(resp)
		if err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(data)}}}, nil, nil
	})
}

// MarshalSetupCheckApply keeps CLI and MCP apply output byte-identical.
func MarshalSetupCheckApply(resp *pb.ApplySetupCheckResponse) ([]byte, error) {
	if resp == nil {
		resp = &pb.ApplySetupCheckResponse{}
	}
	return marshalSetupResponse(resp)
}
