package bossmcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

var errRunCostUnsupported = fmt.Errorf("run cost telemetry is not supported by this backend; run boss cost on the daemon's host")

// An unfiltered report lists every recorded run, hundreds of KB on a busy
// daemon and far past an MCP client's output cap, so the tool lists only the
// newest runs unless asked for more.
const (
	defaultRunCostRunLimit = 20
	maxRunCostRunLimit     = 200
)

func registerRunCostTool(server *mcp.Server, backend Backend, opts Options) {
	addTool(server, opts, &mcp.Tool{
		Name:        "get_run_cost",
		Description: "Agent run cost telemetry (models, calls, subagents, token kinds) as `boss cost --json`. Local only.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args AgentRunCostArgs) (*mcp.CallToolResult, any, error) {
		rb, ok := backend.(AgentRunCostBackend)
		if !ok {
			return errorResult(errRunCostUnsupported), nil, nil
		}
		req, err := args.Request()
		if err != nil {
			return errorResult(err), nil, nil
		}
		if req.SessionId != "" {
			if req.SessionId, err = resolveSessionID(ctx, backend, req.SessionId); err != nil {
				return errorResult(err), nil, nil
			}
		}
		resp, err := rb.GetAgentRunCost(ctx, req)
		if err != nil {
			return errorResult(err), nil, nil
		}
		res, err := jsonResult(NewAgentRunCostReport(resp, runCostToolLimit(args.Limit)))
		return res, nil, err
	})
}

// runCostToolLimit applies the default to an unset limit and caps the rest.
func runCostToolLimit(limit int) int {
	if limit <= 0 {
		return defaultRunCostRunLimit
	}
	return min(limit, maxRunCostRunLimit)
}

// resolveSessionID resolves a full session id or a unique prefix of one,
// archived sessions included, as `boss` does for its session arguments.
func resolveSessionID(ctx context.Context, backend Backend, idOrPrefix string) (string, error) {
	sessions, err := backend.ListSessions(ctx, &pb.ListSessionsRequest{IncludeArchived: true})
	if err != nil {
		return "", fmt.Errorf("list sessions: %w", err)
	}
	var matches []string
	for _, s := range sessions {
		switch id := s.GetId(); {
		case id == idOrPrefix:
			return id, nil
		case strings.HasPrefix(id, idOrPrefix):
			matches = append(matches, id)
		}
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("no session found matching %q", idOrPrefix)
	case 1:
		return matches[0], nil
	default:
		return "", fmt.Errorf("ambiguous session prefix %q matches %d sessions", idOrPrefix, len(matches))
	}
}
