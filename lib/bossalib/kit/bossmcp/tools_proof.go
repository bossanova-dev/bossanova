package bossmcp

import (
	"context"
	"errors"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// SetProofHostingArgs is the typed argument struct for set_proof_hosting.
type SetProofHostingArgs struct {
	OrganizationID string `json:"organization_id" jsonschema:"organization id (required; no default)"`
	IsEnabled      bool   `json:"is_enabled" jsonschema:"turn hosting on (true) or off (false)"`
}

// OpenProofPageArgs is the typed argument struct for open_proof_page.
type OpenProofPageArgs struct {
	RepoID   string `json:"repo_id" jsonschema:"the repo id"`
	PRNumber int32  `json:"pr_number" jsonschema:"the pull request number"`
}

type proofPageLinkResult struct {
	PageURL     string `json:"page_url"`
	HeadSHA     string `json:"head_sha"`
	PublishedAt string `json:"published_at,omitempty"`
}

var (
	errProofHostingUnsupported  = errors.New("proof hosting is served by the hosted Bossanova MCP server; locally, run `boss proof hosting`")
	errProofPageLinkUnsupported = errors.New("proof page keys stay on the daemon that published them; use the local Bossanova MCP server or `boss proof open`")
)

func registerProofReadTools(server *mcp.Server, backend Backend, opts Options) {
	addTool(server, opts, &mcp.Tool{
		Name:        "get_proof_hosting",
		Description: "Report an organization's hosted proof pages setting, including link sharing.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args OrganizationIDArgs) (*mcp.CallToolResult, any, error) {
		hosting, ok := backend.(ProofHostingBackend)
		if !ok {
			return errorResult(errProofHostingUnsupported), nil, nil
		}
		out, err := hosting.GetOrganizationProofHosting(ctx, &pb.GetOrganizationProofHostingRequest{OrganizationId: args.OrganizationID})
		if err != nil {
			return errorResult(err), nil, nil
		}
		return hostedResult(hostedMessageJSON(out))
	})

	addTool(server, opts, &mcp.Tool{
		Name:        "open_proof_page",
		Description: "Return the keyed URL of a PR's newest hosted proof page this daemon published.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args OpenProofPageArgs) (*mcp.CallToolResult, any, error) {
		return openProofPage(ctx, backend, args)
	})
}

func registerProofWriteTools(server *mcp.Server, backend Backend, opts Options) {
	addTool(server, opts, &mcp.Tool{
		Name:        "set_proof_hosting",
		Description: "Turn an organization's hosted proof pages on or off. Owner only.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args SetProofHostingArgs) (*mcp.CallToolResult, any, error) {
		hosting, ok := backend.(ProofHostingBackend)
		if !ok {
			return errorResult(errProofHostingUnsupported), nil, nil
		}
		out, err := hosting.SetOrganizationProofHosting(ctx, &pb.SetOrganizationProofHostingRequest{OrganizationId: args.OrganizationID, IsEnabled: args.IsEnabled})
		if err != nil {
			return errorResult(err), nil, nil
		}
		return hostedResult(hostedMessageJSON(out))
	})
}

func openProofPage(ctx context.Context, backend Backend, args OpenProofPageArgs) (*mcp.CallToolResult, any, error) {
	links, ok := backend.(ProofPageLinkBackend)
	if !ok {
		return errorResult(errProofPageLinkUnsupported), nil, nil
	}
	resp, err := links.GetProofPageLink(ctx, &pb.GetProofPageLinkRequest{RepoId: args.RepoID, PrNumber: args.PRNumber})
	if err != nil {
		return errorResult(err), nil, nil
	}
	out := proofPageLinkResult{PageURL: resp.GetPageUrl(), HeadSHA: resp.GetHeadSha()}
	if resp.GetPublishedAt() != nil {
		out.PublishedAt = resp.GetPublishedAt().AsTime().UTC().Format(time.RFC3339)
	}
	r, err := jsonResult(out)
	return r, nil, err
}
