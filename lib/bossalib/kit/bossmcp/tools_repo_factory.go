package bossmcp

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

var errRepoFactoryUnsupported = fmt.Errorf("repository factory inspection is not supported by this backend")

func registerRepoFactoryTool(server *mcp.Server, backend Backend, opts Options) {
	addTool(server, opts, &mcp.Tool{
		Name:        "get_repo_factory",
		Description: "Read a repo's factory stages, detected tracker and reason code, and masked defaults. Local only. Change stages via update_cron_job, defaults via update_repo, or tracker via adapters.tracker in .boss-skills.json or boss init --tracker.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args RepoIDArgs) (*mcp.CallToolResult, any, error) {
		rb, ok := backend.(RepoFactoryBackend)
		if !ok {
			return errorResult(errRepoFactoryUnsupported), nil, nil
		}
		out, err := rb.GetRepoFactory(ctx, args.RepoID)
		if err != nil {
			return errorResult(err), nil, nil
		}
		if out == nil {
			out = &pb.GetRepoFactoryResponse{}
		}
		return hostedResult(hostedMessageJSON(out))
	})
}
