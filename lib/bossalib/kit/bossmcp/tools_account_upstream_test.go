package bossmcp

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

const mcpVendorKey = "sk-vendor-mcp-secret"

func callAddAccount(t *testing.T, backend *fakeBackend, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	cs := newConnectedClient(t, backend, Options{})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "add_account", Arguments: args})
	if err != nil {
		t.Fatalf("call add_account: %v", err)
	}
	return res
}

func TestAddAccountUpstreamFieldsSendTheProfileAsTheCredential_Accounts_AC301501(t *testing.T) {
	var got *agentcred.UpstreamProfile
	backend := &fakeBackend{addAccount: func(_ context.Context, req *pb.AddAgentAccountRequest) (*pb.AgentAccount, error) {
		p, err := agentcred.ParseUpstreamProfile(req.GetCredential())
		if err != nil {
			return nil, err
		}
		got = p
		return &pb.AgentAccount{Id: "acct-ds", Provider: "claude", Label: "ds1", UpstreamName: p.Name, UpstreamBaseUrl: p.BaseURL.String()}, nil
	}}
	res := callAddAccount(t, backend, map[string]any{
		"provider":    "claude",
		"label":       "ds1",
		"credential":  mcpVendorKey,
		"upstream":    "deepseek",
		"base_url":    "https://api.deepseek.com/anthropic",
		"auth_scheme": "x_api_key",
		"model_map":   map[string]any{"default": "deepseek-chat", "opus": "deepseek-reasoner"},
	})
	if res.IsError {
		t.Fatalf("add_account failed: %s", textOf(t, res))
	}
	if got == nil {
		t.Fatal("add_account never reached the backend")
	}
	if got.Name != "deepseek" || got.BaseURL.String() != "https://api.deepseek.com/anthropic" || got.Scheme != agentcred.AuthSchemeXAPIKey || got.APIKey.Reveal() != mcpVendorKey {
		t.Fatalf("profile = %s %s %s, want deepseek https://api.deepseek.com/anthropic x_api_key with the key", got.Name, got.BaseURL, got.Scheme)
	}
	if got.Models.For("claude-opus-4-1") != "deepseek-reasoner" || got.Models.For("claude-haiku-4-5") != "deepseek-chat" {
		t.Fatalf("model map = %+v", got.Models)
	}
	if out := textOf(t, res); strings.Contains(out, mcpVendorKey) {
		t.Fatalf("add_account output carries the API key: %s", out)
	}
}

func TestAddAccountUpstreamDefaultsToBearer_Accounts_AC301501(t *testing.T) {
	var scheme agentcred.AuthScheme
	backend := &fakeBackend{addAccount: func(_ context.Context, req *pb.AddAgentAccountRequest) (*pb.AgentAccount, error) {
		p, err := agentcred.ParseUpstreamProfile(req.GetCredential())
		if err != nil {
			return nil, err
		}
		scheme = p.Scheme
		return &pb.AgentAccount{Id: "acct-ds"}, nil
	}}
	res := callAddAccount(t, backend, map[string]any{
		"provider": "claude", "label": "ds1", "credential": mcpVendorKey,
		"upstream": "deepseek", "base_url": "https://api.deepseek.com/anthropic",
		"model_map": map[string]any{"default": "deepseek-chat"},
	})
	if res.IsError || scheme != agentcred.AuthSchemeBearer {
		t.Fatalf("scheme = %q, error = %v (%s)", scheme, res.IsError, textOf(t, res))
	}
}

func TestAddAccountRefusesAnIncompleteOrSmuggledProfile_Accounts_AC301501(t *testing.T) {
	profile, err := agentcred.NewUpstreamProfile(agentcred.UpstreamProfileInput{
		Name: "deepseek", BaseURL: "https://api.deepseek.com/anthropic", AuthScheme: agentcred.AuthSchemeBearer,
		APIKey: mcpVendorKey, Models: agentcred.ModelMap{Default: "deepseek-chat"},
	})
	if err != nil {
		t.Fatal(err)
	}
	blob, err := profile.Blob()
	if err != nil {
		t.Fatal(err)
	}
	upstream := map[string]any{"upstream": "deepseek", "base_url": "https://api.deepseek.com/anthropic", "model_map": map[string]any{"default": "deepseek-chat"}}
	with := func(extra map[string]any) map[string]any {
		out := map[string]any{"provider": "claude", "label": "ds1", "credential": mcpVendorKey}
		for k, v := range upstream {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	cases := map[string]map[string]any{
		"upstream on codex":             with(map[string]any{"provider": "codex"}),
		"plain http base URL":           with(map[string]any{"base_url": "http://api.deepseek.com/anthropic"}),
		"no default model":              with(map[string]any{"model_map": map[string]any{"opus": "deepseek-reasoner"}}),
		"unknown auth scheme":           with(map[string]any{"auth_scheme": "basic"}),
		"unknown model family":          with(map[string]any{"model_map": map[string]any{"default": "deepseek-chat", "gpt": "x"}}),
		"no API key":                    with(map[string]any{"credential": ""}),
		"base URL without upstream":     {"provider": "claude", "label": "ds1", "credential": mcpVendorKey, "base_url": "https://api.deepseek.com/anthropic"},
		"profile blob as credential":    {"provider": "claude", "label": "ds1", "credential": string(blob)},
		"profile blob on another agent": {"provider": "codex", "label": "ds1", "credential": string(blob)},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			reached := false
			backend := &fakeBackend{addAccount: func(context.Context, *pb.AddAgentAccountRequest) (*pb.AgentAccount, error) {
				reached = true
				return &pb.AgentAccount{Id: "acct-ds"}, nil
			}}
			res := callAddAccount(t, backend, args)
			if reached || !res.IsError {
				t.Fatalf("add_account sent %s to the daemon: %s", name, textOf(t, res))
			}
			if out := textOf(t, res); strings.Contains(out, mcpVendorKey) {
				t.Fatalf("add_account error carries the API key: %s", out)
			}
		})
	}
}

func TestListAccountsShowsTheUpstreamPool_Accounts_AC301501(t *testing.T) {
	backend := &fakeBackend{listAccounts: func(context.Context, string, bool) ([]*pb.AgentAccount, error) {
		return []*pb.AgentAccount{{Id: "acct-ds", Provider: "claude", Label: "ds1", UpstreamName: "deepseek", UpstreamBaseUrl: "https://api.deepseek.com/anthropic"}}, nil
	}}
	cs := newConnectedClient(t, backend, Options{})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_accounts", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("list_accounts: %v %v", err, res)
	}
	out := textOf(t, res)
	for _, want := range []string{`"upstream_name": "deepseek"`, `"upstream_base_url": "https://api.deepseek.com/anthropic"`} {
		if !strings.Contains(out, want) {
			t.Errorf("list_accounts output lacks %s: %s", want, out)
		}
	}
}
