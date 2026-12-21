package account

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/models"
)

// TestPickInPool_Accounts_AC301512: a pool-filtered pick returns the best key of
// the named pool and never crosses into another, while the default pick stays
// on Anthropic accounts only.
func TestPickInPool_Accounts_AC301512(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	reg := &stubRegistry{accounts: []Meta{
		{ID: "anth-1", Provider: "claude", Status: "active", Health: "ok", Priority: 1},
		{ID: "ds-1", Provider: "claude", Status: "active", Health: "ok", Priority: 1, UpstreamName: "deepseek"},
		{ID: "ds-2", Provider: "claude", Status: "active", Health: "ok", Priority: 5, UpstreamName: "deepseek"},
		{ID: "zai-1", Provider: "claude", Status: "active", Health: "ok", Priority: 1, UpstreamName: "zai"},
	}}
	r := NewResolver(reg, &stubMaterializer{}, zerolog.Nop())
	ctx := context.Background()

	pick := func(pool, exclude string) string {
		t.Helper()
		id, err := r.PickInPool(ctx, "claude", pool, "", exclude, now)
		if err != nil {
			t.Fatalf("PickInPool(%q): %v", pool, err)
		}
		return id
	}
	if got := pick("deepseek", ""); got != "ds-1" {
		t.Fatalf("deepseek pick = %q, want the first deepseek key", got)
	}
	if got := pick("deepseek", "ds-1"); got != "ds-2" {
		t.Fatalf("deepseek pick excluding ds-1 = %q, want ds-2", got)
	}
	if got := pick("zai", ""); got != "zai-1" {
		t.Fatalf("zai pick = %q", got)
	}
	if got := pick("zai", "zai-1"); got != SystemDefaultAgentAccountID {
		t.Fatalf("an exhausted pool must not spill into another one, got %q", got)
	}
	for _, anthropic := range []string{"", models.AnthropicPool} {
		if got := pick(anthropic, ""); got != "anth-1" {
			t.Fatalf("pool %q pick = %q, want the Anthropic account", anthropic, got)
		}
	}
	if got, _ := r.DefaultAgentAccountID(ctx, "claude", "", now); got != "anth-1" {
		t.Fatalf("default pick = %q, want Anthropic only", got)
	}
}

func TestValidateSubagentPool_Accounts_AC301513(t *testing.T) {
	cases := []struct {
		name    string
		req     SubagentRequest
		wantErr string // substring; "" = accepted
	}{
		{"no pool asked", SubagentRequest{}, ""},
		{"vendor subagents under an anthropic main", SubagentRequest{Pool: "deepseek", PoolModel: "deepseek-chat", KnownPools: []string{"deepseek"}}, ""},
		{"anthropic subagents under a vendor main", SubagentRequest{MainPool: "zai", MainModels: []string{"glm-5.1", "glm-4.5-air"}, Pool: models.AnthropicPool, PoolModel: AnthropicSubagentModel, KnownPools: []string{"zai"}}, ""},
		{"codex refused", SubagentRequest{Agent: "codex", Pool: "deepseek", PoolModel: "deepseek-chat", KnownPools: []string{"deepseek"}}, "only for Claude"},
		{"antigravity refused", SubagentRequest{Agent: "antigravity", Pool: "deepseek", PoolModel: "deepseek-chat", KnownPools: []string{"deepseek"}}, "only for Claude"},
		{"same as the main pool", SubagentRequest{MainPool: "zai", Pool: "zai", PoolModel: "glm", KnownPools: []string{"zai"}}, "already the main agent's pool"},
		{"anthropic under an anthropic main", SubagentRequest{Pool: models.AnthropicPool, PoolModel: AnthropicSubagentModel}, "already the main agent's pool"},
		{"unknown pool lists the existing ones", SubagentRequest{Pool: "nope", PoolModel: "x", KnownPools: []string{"zai", "deepseek"}}, "existing pools: deepseek, zai, anthropic"},
		{"pool model collides with the main pool's", SubagentRequest{MainPool: "zai", MainModels: []string{"glm-5.1"}, Pool: "deepseek", PoolModel: "glm-5.1", KnownPools: []string{"zai", "deepseek"}}, "could not be told apart"},
		{"claude-prefixed pool model under an anthropic main", SubagentRequest{Pool: "deepseek", PoolModel: "claude-sonnet-4-5", KnownPools: []string{"deepseek"}}, "could not be told apart"},
		{"pool without a model id", SubagentRequest{Pool: "deepseek", KnownPools: []string{"deepseek"}}, "no default model id"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateSubagentPool(tc.req)
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("unexpected refusal: %v", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("error = %v, want one containing %q", err, tc.wantErr)
			}
		})
	}
}

// TestValidateSubagentPool_ExplicitMainModel_Accounts_AC301513: the model the
// operator asked the main agent to run is sent unchanged on every main request,
// so the subagent model must differ from it as well as from the pool's model map.
func TestValidateSubagentPool_ExplicitMainModel_Accounts_AC301513(t *testing.T) {
	cases := []struct {
		name    string
		req     SubagentRequest
		wantErr string
	}{
		{"vendor main run on the raw anthropic subagent id", SubagentRequest{MainPool: "zai", MainModels: []string{"glm-5.1"}, MainModel: AnthropicSubagentModel, Pool: models.AnthropicPool, PoolModel: AnthropicSubagentModel, KnownPools: []string{"zai"}}, "could not be told apart"},
		{"explicit model equal to a vendor subagent id", SubagentRequest{MainPool: "zai", MainModels: []string{"glm-5.1"}, MainModel: "deepseek-chat", Pool: "deepseek", PoolModel: "deepseek-chat", KnownPools: []string{"zai", "deepseek"}}, "could not be told apart"},
		{"anthropic main with a vendor id as its model", SubagentRequest{MainModel: "deepseek-chat", Pool: "deepseek", PoolModel: "deepseek-chat", KnownPools: []string{"deepseek"}}, "could not be told apart"},
		{"explicit model that differs", SubagentRequest{MainPool: "zai", MainModels: []string{"glm-5.1"}, MainModel: "glm-4.5-air", Pool: models.AnthropicPool, PoolModel: AnthropicSubagentModel, KnownPools: []string{"zai"}}, ""},
		{"no explicit model", SubagentRequest{MainPool: "zai", MainModels: []string{"glm-5.1"}, Pool: models.AnthropicPool, PoolModel: AnthropicSubagentModel, KnownPools: []string{"zai"}}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateSubagentPool(tc.req)
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("unexpected refusal: %v", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("error = %v, want one containing %q", err, tc.wantErr)
			}
		})
	}
}
