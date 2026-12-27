package server

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/session"
)

// TestResolveSessionSubagentPool_CodexChildren_Accounts_AC301530: a Codex or
// Antigravity session's subagent pool names a pool that exists and has a usable
// key, and is stored as the pool name alone; the account is the companion
// token's binding, not a column. anthropic is the children's default, so it
// stores nothing.
func TestResolveSessionSubagentPool_CodexChildren_Accounts_AC301530(t *testing.T) {
	f := newPoolFixture(t)
	ctx := context.Background()

	for _, agent := range []string{"codex", "antigravity"} {
		for pool, want := range map[string]models.SubagentBinding{
			"zai":                {Pool: "zai"},
			"deepseek":           {Pool: "deepseek"},
			models.AnthropicPool: {},
			"":                   {},
		} {
			got, err := f.srv.resolveSessionSubagentPool(ctx, agent, "", pool, "")
			if err != nil || got != want {
				t.Fatalf("%s pool %q: %+v, %v; want %+v", agent, pool, got, err, want)
			}
		}
	}
}

// TestResolveSessionSubagentPool_Refusals_Accounts_AC301530: each misuse is
// refused before anything is created, with text that says what to do.
func TestResolveSessionSubagentPool_Refusals_Accounts_AC301530(t *testing.T) {
	f := newPoolFixture(t)
	ctx := context.Background()

	t.Run("unknown pool lists the pools", func(t *testing.T) {
		_, err := f.srv.resolveSessionSubagentPool(ctx, "codex", "", "nope", "")
		if codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "existing pools: deepseek, zai, anthropic") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("an agent with no Claude children", func(t *testing.T) {
		_, err := f.srv.resolveSessionSubagentPool(ctx, "opencode", "", "zai", "")
		if codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "only for Claude, Codex, Antigravity and Grok sessions; this one runs opencode") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("a pool with no usable key", func(t *testing.T) {
		g := newPoolFixture(t)
		disabled := domain.AgentAccountStatusDisabled
		if _, err := g.srv.accounts.Update(ctx, g.zai.Id, domain.UpdateAgentAccountParams{Status: &disabled}); err != nil {
			t.Fatalf("disable the pool's only key: %v", err)
		}
		_, err := g.srv.resolveSessionSubagentPool(ctx, "codex", "", "zai", "")
		if codeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "pool zai has no usable account") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("no failover proxy", func(t *testing.T) {
		g := newPoolFixture(t)
		g.srv.lifecycle = session.NewLifecycle(nil, nil, nil, nil, nil, nil, nil, nil, zerolog.Nop())
		_, err := g.srv.resolveSessionSubagentPool(ctx, "codex", "", "zai", "")
		if codeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "only through the failover proxy") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("a chat cannot hold its own", func(t *testing.T) {
		_, err := f.srv.resolveSubagentBinding(ctx, "codex", "", "zai", "")
		if codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "follow the subagent pool set when the session was created") {
			t.Fatalf("err = %v", err)
		}
	})
}
