package bossmcp

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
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

// addProfile is the profile an add_account request resolves to for a pool
// that does not exist yet.
func addProfile(t *testing.T, req *pb.AddAgentAccountRequest) *agentcred.UpstreamProfile {
	t.Helper()
	add, err := agentcred.ParseUpstreamAdd(req.GetCredential())
	if err != nil {
		t.Fatalf("credential is not an add request: %v", err)
	}
	p, err := add.ForNewPool()
	if err != nil {
		t.Fatalf("add request names no endpoint: %v", err)
	}
	return p
}

func TestAddAccountUpstreamFieldsSendTheRequestAsTheCredential_Accounts_AC301501(t *testing.T) {
	var got *agentcred.UpstreamProfile
	backend := &fakeBackend{addAccount: func(_ context.Context, req *pb.AddAgentAccountRequest) (*pb.AgentAccount, error) {
		p := addProfile(t, req)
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

// An unstated auth scheme travels blank: the daemon takes the pool's, and only
// defaults a new pool to bearer. A client-side bearer would trip the pool
// equality check on an x_api_key pool.
func TestAddAccountUpstreamLeavesAnUnstatedSchemeToTheDaemon_Accounts_AC301501(t *testing.T) {
	var add *agentcred.UpstreamAdd
	backend := &fakeBackend{addAccount: func(_ context.Context, req *pb.AddAgentAccountRequest) (*pb.AgentAccount, error) {
		a, err := agentcred.ParseUpstreamAdd(req.GetCredential())
		if err != nil {
			return nil, err
		}
		add = a
		return &pb.AgentAccount{Id: "acct-ds"}, nil
	}}
	res := callAddAccount(t, backend, map[string]any{
		"provider": "claude", "label": "ds1", "credential": mcpVendorKey,
		"upstream": "deepseek", "base_url": "https://api.deepseek.com/anthropic",
		"model_map": map[string]any{"default": "deepseek-chat"},
	})
	if res.IsError || add == nil || add.AuthScheme != "" {
		t.Fatalf("add = %+v, error = %v (%s)", add, res.IsError, textOf(t, res))
	}
	if p, err := add.ForNewPool(); err != nil || p.Scheme != agentcred.AuthSchemeBearer {
		t.Fatalf("a new pool's scheme = %q (%v), want bearer", p, err)
	}
}

func TestAddAccountPresetFillsThePoolProfile(t *testing.T) {
	for _, preset := range agentcred.UpstreamPresets() {
		if preset.Name == agentcred.PresetCustom {
			continue
		}
		t.Run(preset.Name, func(t *testing.T) {
			var got *agentcred.UpstreamAdd
			backend := &fakeBackend{addAccount: func(_ context.Context, req *pb.AddAgentAccountRequest) (*pb.AgentAccount, error) {
				a, err := agentcred.ParseUpstreamAdd(req.GetCredential())
				if err != nil {
					return nil, err
				}
				got = a
				return &pb.AgentAccount{Id: "acct-1", UpstreamName: a.Name}, nil
			}}
			res := callAddAccount(t, backend, map[string]any{"provider": "claude", "label": "k1", "credential": mcpVendorKey, "preset": preset.Name})
			if res.IsError || got == nil {
				t.Fatalf("preset %s: error = %v (%s)", preset.Name, res.IsError, textOf(t, res))
			}
			if got.Name != preset.PoolName(preset.DefaultModel()) || got.BaseURL != preset.BaseURL || got.AuthScheme != preset.Scheme || got.Models != agentcred.SingleModel(preset.DefaultModel()) {
				t.Fatalf("preset %s: request = %+v, want the preset's pool name, endpoint, scheme and every tier on %s", preset.Name, got, preset.DefaultModel())
			}
		})
	}
}

func TestAddAccountToAnExistingPoolNeedsOnlyItsNameAndTheKey(t *testing.T) {
	var got *agentcred.UpstreamAdd
	backend := &fakeBackend{addAccount: func(_ context.Context, req *pb.AddAgentAccountRequest) (*pb.AgentAccount, error) {
		a, err := agentcred.ParseUpstreamAdd(req.GetCredential())
		if err != nil {
			return nil, err
		}
		got = a
		return &pb.AgentAccount{Id: "acct-2", UpstreamName: a.Name}, nil
	}}
	res := callAddAccount(t, backend, map[string]any{"provider": "claude", "label": "zai-2", "credential": mcpVendorKey, "upstream": "zai"})
	if res.IsError || got == nil {
		t.Fatalf("error = %v (%s)", res.IsError, textOf(t, res))
	}
	if got.Name != "zai" || got.BaseURL != "" || got.AuthScheme != "" || got.Models != (agentcred.ModelMap{}) || got.NewPool {
		t.Fatalf("request = %+v, want the pool name and key only", got)
	}
}

func TestAddAccountNewPoolFlagTravelsAndThePoolIsNotConfirmed(t *testing.T) {
	var got *agentcred.UpstreamAdd
	backend := &fakeBackend{addAccount: func(_ context.Context, req *pb.AddAgentAccountRequest) (*pb.AgentAccount, error) {
		a, err := agentcred.ParseUpstreamAdd(req.GetCredential())
		if err != nil {
			return nil, err
		}
		got = a
		return &pb.AgentAccount{Id: "acct-3", UpstreamName: a.Name}, nil
	}}
	res := callAddAccount(t, backend, map[string]any{"provider": "claude", "label": "kimi-1", "credential": mcpVendorKey, "preset": "kimi", "new_pool": true})
	if res.IsError || got == nil || !got.NewPool {
		t.Fatalf("error = %v, request = %+v (%s)", res.IsError, got, textOf(t, res))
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
		"new pool without upstream":     {"provider": "claude", "label": "ds1", "credential": mcpVendorKey, "new_pool": true},
		"unknown preset":                {"provider": "claude", "label": "ds1", "credential": mcpVendorKey, "preset": "nonesuch"},
		"custom preset without a name":  {"provider": "claude", "label": "ds1", "credential": mcpVendorKey, "preset": "custom", "base_url": "https://api.example.com/anthropic", "model_map": map[string]any{"default": "m"}},
		"preset on codex":               {"provider": "codex", "label": "ds1", "credential": mcpVendorKey, "preset": "zai"},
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

func TestListAccountsSummarizesEachPoolWithoutKeys(t *testing.T) {
	key := func(id, pool, status, health string) *pb.AgentAccount {
		return &pb.AgentAccount{Id: id, Provider: "claude", Label: id, Status: status, Health: health, UpstreamName: pool, UpstreamBaseUrl: "https://" + pool + ".example.com/anthropic"}
	}
	backend := &fakeBackend{listAccounts: func(context.Context, string, bool) ([]*pb.AgentAccount, error) {
		return []*pb.AgentAccount{
			{Id: "anthropic", Provider: "claude", Label: "main", Status: "active", Health: "ok"},
			key("z1", "zai", "active", "ok"), key("z2", "zai", "active", "failed"),
			key("k1", "kimi", "active", "ok"),
		}, nil
	}}
	cs := newConnectedClient(t, backend, Options{})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_accounts", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("list_accounts: %v %v", err, res)
	}
	var out struct {
		Accounts []*pb.AgentAccount      `json:"accounts"`
		Pools    []agentcred.PoolSummary `json:"pools"`
	}
	if err := json.Unmarshal([]byte(textOf(t, res)), &out); err != nil {
		t.Fatalf("list_accounts output is not an object with accounts and pools: %v", err)
	}
	if len(out.Accounts) != 4 {
		t.Fatalf("accounts = %d, want 4", len(out.Accounts))
	}
	want := []agentcred.PoolSummary{
		{Name: "kimi", BaseURL: "https://kimi.example.com/anthropic", Keys: 1, Ready: 1, Health: agentcred.PoolHealthOK},
		{Name: "zai", BaseURL: "https://zai.example.com/anthropic", Keys: 2, Ready: 1, Failed: 1, Health: agentcred.PoolHealthDegraded},
	}
	if !reflect.DeepEqual(out.Pools, want) {
		t.Fatalf("pools = %+v, want %+v", out.Pools, want)
	}
}

func TestListAccountsPoolsIsAnEmptyArrayWithoutThirdPartyAccounts(t *testing.T) {
	backend := &fakeBackend{listAccounts: func(context.Context, string, bool) ([]*pb.AgentAccount, error) {
		return []*pb.AgentAccount{{Id: "a1", Provider: "claude", Label: "main"}}, nil
	}}
	cs := newConnectedClient(t, backend, Options{})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_accounts", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("list_accounts: %v %v", err, res)
	}
	if out := textOf(t, res); !strings.Contains(out, `"pools": []`) {
		t.Fatalf("list_accounts output lacks an empty pools array: %s", out)
	}
}

func TestAddAccountModelRoutesEveryTierAndNamesThePool(t *testing.T) {
	var got *agentcred.UpstreamAdd
	backend := &fakeBackend{addAccount: func(_ context.Context, req *pb.AddAgentAccountRequest) (*pb.AgentAccount, error) {
		a, err := agentcred.ParseUpstreamAdd(req.GetCredential())
		if err != nil {
			return nil, err
		}
		got = a
		return &pb.AgentAccount{Id: "acct-4", UpstreamName: a.Name}, nil
	}}
	res := callAddAccount(t, backend, map[string]any{"provider": "claude", "label": "or-1", "credential": mcpVendorKey, "preset": "openrouter", "model": "minimax/minimax-m4"})
	if res.IsError || got == nil {
		t.Fatalf("error = %v (%s)", res.IsError, textOf(t, res))
	}
	if got.Models != agentcred.SingleModel("minimax/minimax-m4") || got.Name != "openrouter-minimax-m4" {
		t.Fatalf("request = %+v, want every tier on minimax in a pool named for it", got)
	}
}

func TestAddAccountRefusesAModelWithAModelMapOrWithoutAPool(t *testing.T) {
	for name, args := range map[string]map[string]any{
		"model and map":        {"provider": "claude", "label": "k", "credential": mcpVendorKey, "preset": "zai", "model": "glm-5.4", "model_map": map[string]any{"default": "x"}},
		"model without a pool": {"provider": "claude", "label": "k", "credential": mcpVendorKey, "model": "glm-5.4"},
	} {
		t.Run(name, func(t *testing.T) {
			reached := false
			backend := &fakeBackend{addAccount: func(context.Context, *pb.AddAgentAccountRequest) (*pb.AgentAccount, error) {
				reached = true
				return &pb.AgentAccount{}, nil
			}}
			if res := callAddAccount(t, backend, args); reached || !res.IsError {
				t.Fatalf("add_account sent %s to the daemon: %s", name, textOf(t, res))
			}
		})
	}
}

// list_accounts shows the presets with their curated models, so a client can
// offer a picker and an agent can choose a valid model id.
func TestListAccountsListsThePresetsWithTheirModels(t *testing.T) {
	backend := &fakeBackend{listAccounts: func(context.Context, string, bool) ([]*pb.AgentAccount, error) { return nil, nil }}
	cs := newConnectedClient(t, backend, Options{})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_accounts", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("list_accounts: %v %v", err, res)
	}
	var out struct {
		Presets []agentcred.UpstreamPreset `json:"presets"`
	}
	if err := json.Unmarshal([]byte(textOf(t, res)), &out); err != nil {
		t.Fatal(err)
	}
	want := agentcred.UpstreamPresets()
	if len(out.Presets) != len(want) {
		t.Fatalf("presets = %+v, want the preset table", out.Presets)
	}
	for i, p := range want {
		got := out.Presets[i]
		if got.Name != p.Name || got.BaseURL != p.BaseURL || !slices.Equal(got.ModelChoices, p.ModelChoices) {
			t.Errorf("preset %d = %+v, want %s with models %v", i, got, p.Name, p.ModelChoices)
		}
	}
	if strings.Contains(textOf(t, res), "model_map") {
		t.Fatal("list_accounts exposes a model map")
	}
}
