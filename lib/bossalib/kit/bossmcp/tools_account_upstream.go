package bossmcp

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func addAccount(ctx context.Context, backend Backend, args AddAgentAccountArgs) (*mcp.CallToolResult, any, error) {
	req, err := addAgentAccountRequest(args)
	if err != nil {
		return errorResult(err), nil, nil
	}
	out, err := backend.AddAgentAccount(ctx, req)
	if err != nil {
		return errorResult(err), nil, nil
	}
	r, err := jsonResult(out)
	return r, nil, err
}

// addAgentAccountRequest builds the add_account request. With upstream or
// preset set it builds the add-a-key-to-a-pool request from the explicit
// fields, with credential as the API key, and sends it as the credential, as
// boss account add --upstream and --preset do. The request names the pool and
// carries only what the caller stated plus the preset's values; the daemon
// fills the rest from an existing pool and refuses an unknown pool name unless
// new_pool is set.
func addAgentAccountRequest(args AddAgentAccountArgs) (*pb.AddAgentAccountRequest, error) {
	req := &pb.AddAgentAccountRequest{
		Provider:   args.Provider,
		Label:      args.Label,
		Priority:   args.Priority,
		Credential: []byte(args.Credential),
	}
	if args.Upstream == "" && args.Preset == "" {
		if args.BaseURL != "" || args.AuthScheme != "" || args.Model != "" || args.ModelMap != nil || args.NewPool {
			return nil, errors.New("base_url, auth_scheme, model, model_map and new_pool need upstream or preset")
		}
		if agentcred.DeclaresUpstreamProfile(req.Credential) || (args.Provider == "claude" && agentcred.IsUpstreamProfileBlob(req.Credential)) {
			return nil, errors.New("add a third-party upstream account with upstream or preset, its API key as credential, and base_url and model for a new pool")
		}
		return req, nil
	}
	if args.Provider != "claude" {
		return nil, errors.New("upstream and preset are claude only")
	}
	models, err := agentcred.ParseModelMap(args.ModelMap)
	if err != nil {
		return nil, err
	}
	add, err := agentcred.BuildUpstreamAdd(args.Preset, args.Model, agentcred.UpstreamAddInput{
		Name:       args.Upstream,
		BaseURL:    args.BaseURL,
		AuthScheme: agentcred.AuthScheme(args.AuthScheme),
		APIKey:     args.Credential,
		Models:     models,
		NewPool:    args.NewPool,
	})
	if err != nil {
		return nil, err
	}
	blob, err := add.Blob()
	if err != nil {
		return nil, errors.New("encode upstream request")
	}
	req.Credential = blob
	return req, nil
}
