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

// addAgentAccountRequest builds the add_account request. With upstream set it
// builds the third-party profile from the explicit fields, with credential as
// the API key, and sends the profile as the credential, as boss account add
// --upstream does.
func addAgentAccountRequest(args AddAgentAccountArgs) (*pb.AddAgentAccountRequest, error) {
	req := &pb.AddAgentAccountRequest{
		Provider:   args.Provider,
		Label:      args.Label,
		Priority:   args.Priority,
		Credential: []byte(args.Credential),
	}
	if args.Upstream == "" {
		if args.BaseURL != "" || args.AuthScheme != "" || args.ModelMap != nil {
			return nil, errors.New("base_url, auth_scheme and model_map need upstream")
		}
		if agentcred.DeclaresUpstreamProfile(req.Credential) || (args.Provider == "claude" && agentcred.IsUpstreamProfileBlob(req.Credential)) {
			return nil, errors.New("add a third-party upstream account with upstream, base_url, auth_scheme and model_map, and its API key as credential")
		}
		return req, nil
	}
	if args.Provider != "claude" {
		return nil, errors.New("upstream is claude only")
	}
	scheme := agentcred.AuthScheme(args.AuthScheme)
	if scheme == "" {
		scheme = agentcred.AuthSchemeBearer
	}
	models, err := agentcred.ParseModelMap(args.ModelMap)
	if err != nil {
		return nil, err
	}
	profile, err := agentcred.NewUpstreamProfile(agentcred.UpstreamProfileInput{
		Name:       args.Upstream,
		BaseURL:    args.BaseURL,
		AuthScheme: scheme,
		APIKey:     args.Credential,
		Models:     models,
	})
	if err != nil {
		return nil, err
	}
	blob, err := profile.Blob()
	if err != nil {
		return nil, errors.New("encode upstream profile")
	}
	req.Credential = blob
	return req, nil
}
