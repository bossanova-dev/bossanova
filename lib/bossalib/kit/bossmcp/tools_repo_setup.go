package bossmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

var errRepoSetupUnsupported = fmt.Errorf("repository setup projection is not supported by this backend")

func registerRepoSetupTool(server *mcp.Server, backend Backend, opts Options) {
	addTool(server, opts, &mcp.Tool{
		Name:        "get_repo_setup",
		Description: "Read a repository's effective setup projection (tracker, commands, scripts, stages, merge policy and trust) with each field's source. Local only.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args RepoIDArgs) (*mcp.CallToolResult, any, error) {
		rb, ok := backend.(RepoSetupBackend)
		if !ok {
			return errorResult(errRepoSetupUnsupported), nil, nil
		}
		repoID := strings.TrimSpace(args.RepoID)
		if repoID == "" {
			return errorResult(errors.New("repo_id is required")), nil, nil
		}
		out, err := rb.GetRepoSetup(ctx, repoID)
		if err != nil {
			return errorResult(err), nil, nil
		}
		b, err := marshalRepoSetup(out)
		if err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: string(b)}},
		}, nil, nil
	})
}

func marshalRepoSetup(resp *pb.GetRepoSetupResponse) ([]byte, error) {
	if resp == nil {
		resp = &pb.GetRepoSetupResponse{}
	}
	raw, err := hostedJSON.Marshal(resp)
	if err != nil {
		return nil, fmt.Errorf("marshal repo setup: %w", err)
	}
	var out bytes.Buffer
	if err := json.Indent(&out, raw, "", "  "); err != nil {
		return nil, fmt.Errorf("indent repo setup: %w", err)
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}
