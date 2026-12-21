package server

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/account"
	"github.com/recurser/bossd/internal/accountwiring"
	"github.com/recurser/bossd/internal/domain"
)

type poolFixture struct {
	srv       *Server
	anthropic *pb.AgentAccount
	deepseek  *pb.AgentAccount
	zai       *pb.AgentAccount
}

// poolServerWithResolver is poolServer with the account resolver wired.
func poolServerWithResolver(t *testing.T) *Server {
	t.Helper()
	srv, accts := newAccountServer(t, newFakeCredStore(), nil)
	srv.accountSmoke = &fakePinger{}
	srv.resolver = account.NewResolver(accountwiring.NewRegistry(accts), nil, zerolog.Nop())
	return srv
}

// newPoolFixture has an Anthropic account and one key in each of two
// third-party pools, with different model maps.
func newPoolFixture(t *testing.T) poolFixture {
	t.Helper()
	srv := poolServerWithResolver(t)
	f := poolFixture{srv: srv}
	f.anthropic = mustAddClaude(t, srv, "anthropic", []byte("oauth-blob"))
	var err error
	if f.deepseek, err = addClaude(srv, "ds-1", profileBlobWithModels(t, "deepseek", "https://api.deepseek.com/anthropic", "sk-fake-ds", agentcred.ModelMap{Default: "deepseek-chat", Opus: "deepseek-reasoner"})); err != nil {
		t.Fatalf("add deepseek: %v", err)
	}
	if f.zai, err = addClaude(srv, "zai-1", profileBlobWithModels(t, "zai", "https://api.z.ai/api/anthropic", "sk-fake-zai", agentcred.ModelMap{Default: "glm-5.1", Haiku: "glm-4.5-air"})); err != nil {
		t.Fatalf("add zai: %v", err)
	}
	return f
}

func codeOf(err error) connect.Code { return connect.CodeOf(err) }

// TestResolveMainPoolAccount_Accounts_AC301512: --pool binds the pool's own key,
// "anthropic" binds an Anthropic account, and an unknown pool or a non-Claude
// agent is refused before anything is created.
func TestResolveMainPoolAccount_Accounts_AC301512(t *testing.T) {
	f := newPoolFixture(t)
	ctx := context.Background()

	for pool, want := range map[string]string{"deepseek": f.deepseek.Id, "zai": f.zai.Id, models.AnthropicPool: f.anthropic.Id} {
		got, err := f.srv.resolveMainPoolAccount(ctx, pool, "claude", "")
		if err != nil || got != want {
			t.Fatalf("pool %s: %q, %v; want %q", pool, got, err, want)
		}
	}
	if got, err := f.srv.resolveMainPoolAccount(ctx, "", "claude", ""); err != nil || got != "" {
		t.Fatalf("no pool: %q, %v; want no choice", got, err)
	}
	_, err := f.srv.resolveMainPoolAccount(ctx, "nope", "claude", "")
	if codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "existing pools: deepseek, zai, anthropic") {
		t.Fatalf("unknown pool: %v, want InvalidArgument listing the pools", err)
	}
	if _, err := f.srv.resolveMainPoolAccount(ctx, "deepseek", "codex", ""); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("codex with a pool: %v, want InvalidArgument", err)
	}
}

// TestResolveSubagentBinding_Accounts_AC301513 covers the choices an operator
// can make and the refusals that keep a subagent request distinguishable.
func TestResolveSubagentBinding_Accounts_AC301513(t *testing.T) {
	f := newPoolFixture(t)
	ctx := context.Background()

	t.Run("vendor subagents under an Anthropic main", func(t *testing.T) {
		b, err := f.srv.resolveSubagentBinding(ctx, "claude", f.anthropic.Id, "deepseek", "")
		want := models.SubagentBinding{Pool: "deepseek", AccountID: f.deepseek.Id, Model: "deepseek-chat"}
		if err != nil || b != want {
			t.Fatalf("binding = %+v, %v; want %+v", b, err, want)
		}
	})
	t.Run("Anthropic subagents under a vendor main", func(t *testing.T) {
		b, err := f.srv.resolveSubagentBinding(ctx, "claude", f.zai.Id, models.AnthropicPool, "")
		want := models.SubagentBinding{Pool: models.AnthropicPool, AccountID: f.anthropic.Id, Model: account.AnthropicSubagentModel}
		if err != nil || b != want {
			t.Fatalf("binding = %+v, %v; want %+v", b, err, want)
		}
	})
	t.Run("another vendor under a vendor main", func(t *testing.T) {
		b, err := f.srv.resolveSubagentBinding(ctx, "claude", f.zai.Id, "deepseek", "")
		if err != nil || b.Pool != "deepseek" || b.Model != "deepseek-chat" {
			t.Fatalf("binding = %+v, %v", b, err)
		}
	})
	t.Run("no pool asked", func(t *testing.T) {
		if b, err := f.srv.resolveSubagentBinding(ctx, "claude", f.zai.Id, "", ""); err != nil || b.IsSet() {
			t.Fatalf("binding = %+v, %v; want none", b, err)
		}
	})
	refusals := []struct {
		name    string
		agent   string
		main    string
		pool    string
		wantSub string
	}{
		{"codex", "codex", "", "deepseek", "only for Claude"},
		{"antigravity", "antigravity", "", "deepseek", "only for Claude"},
		{"same as the main pool", "claude", f.zai.Id, "zai", "already the main agent's pool"},
		{"anthropic under an Anthropic main", "claude", f.anthropic.Id, models.AnthropicPool, "already the main agent's pool"},
		{"unknown pool", "claude", f.anthropic.Id, "nope", "existing pools: deepseek, zai, anthropic"},
	}
	for _, tc := range refusals {
		t.Run("refuses "+tc.name, func(t *testing.T) {
			_, err := f.srv.resolveSubagentBinding(ctx, tc.agent, tc.main, tc.pool, "")
			if codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("err = %v, want InvalidArgument containing %q", err, tc.wantSub)
			}
		})
	}
}

// TestResolveSubagentBinding_RefusesACollidingModelID_Accounts_AC301513: a pool
// whose default id is one the main pool can send could not be told apart from
// the main agent, so it is refused; the same ids under an Anthropic main are
// fine because Anthropic requests carry claude- ids.
func TestResolveSubagentBinding_RefusesACollidingModelID_Accounts_AC301513(t *testing.T) {
	srv := poolServerWithResolver(t)
	gamma, err := addClaude(srv, "c-1", profileBlobWithModels(t, "gamma", "https://c.example.com/anthropic", "sk-fake-c", agentcred.ModelMap{Default: "gamma-main", Haiku: "delta-id"}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := addClaude(srv, "d-1", profileBlobWithModels(t, "delta", "https://d.example.com/anthropic", "sk-fake-d", agentcred.ModelMap{Default: "delta-id"})); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if _, err := srv.resolveSubagentBinding(ctx, "claude", gamma.Id, "delta", ""); err == nil ||
		!strings.Contains(err.Error(), "could not be told apart") {
		t.Fatalf("a pool id the main pool also serves must be refused, got %v", err)
	}
	if b, err := srv.resolveSubagentBinding(ctx, "claude", "", "delta", ""); err != nil || b.Model != "delta-id" {
		t.Fatalf("the same pool under an Anthropic main: %+v, %v", b, err)
	}
}

// TestBindNewChatPools_Accounts_AC301512: a new chat's pool becomes its own
// account, its subagent pool its own binding, "" an explicit same-pool choice,
// and an unset field leaves the row to inherit.
func TestBindNewChatPools_Accounts_AC301512(t *testing.T) {
	f := newPoolFixture(t)
	ctx := context.Background()
	str := func(s string) *string { return &s }

	var p domain.CreateAgentChatParams
	if err := f.srv.bindNewChatPools(ctx, &pb.RecordChatRequest{Pool: str("zai"), SubagentPool: str("anthropic")}, "claude", "", &p); err != nil {
		t.Fatalf("bind: %v", err)
	}
	if p.AccountID == nil || *p.AccountID != f.zai.Id {
		t.Fatalf("chat account = %v, want the zai key", p.AccountID)
	}
	if p.Subagent == nil || p.Subagent.Pool != models.AnthropicPool || p.Subagent.AccountID != f.anthropic.Id {
		t.Fatalf("subagent binding = %+v", p.Subagent)
	}

	p = domain.CreateAgentChatParams{}
	if err := f.srv.bindNewChatPools(ctx, &pb.RecordChatRequest{Pool: str("deepseek"), SubagentPool: str("")}, "claude", "", &p); err != nil {
		t.Fatalf("bind explicit none: %v", err)
	}
	if p.Subagent == nil || p.Subagent.IsSet() {
		t.Fatalf("an explicit empty subagent pool must be a zero binding, got %+v", p.Subagent)
	}

	p = domain.CreateAgentChatParams{}
	if err := f.srv.bindNewChatPools(ctx, &pb.RecordChatRequest{}, "claude", "", &p); err != nil || p.AccountID != nil || p.Subagent != nil {
		t.Fatalf("no choice: %+v, %v; want the params untouched", p, err)
	}

	p = domain.CreateAgentChatParams{}
	if err := f.srv.bindNewChatPools(ctx, &pb.RecordChatRequest{Pool: str("zai"), SubagentPool: str("zai")}, "claude", "", &p); err == nil {
		t.Fatal("the same pool for main and subagents must be refused")
	}
	if p.AccountID != nil && p.Subagent != nil {
		t.Fatal("a refusal must not leave a half-bound chat")
	}
}

// TestSessionCreateRefusesPoolAndAccount_Accounts_AC301512: the two choices of
// the main agent's account cannot both be given.
func TestSessionCreateRefusesPoolAndAccount_Accounts_AC301512(t *testing.T) {
	f := newPoolFixture(t)
	pool, acct := "zai", f.anthropic.Id
	_, _, err := f.srv.resolveSessionAgentAccount(context.Background(), &pb.CreateSessionRequest{Pool: &pool, AccountId: &acct})
	if codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("pool with account_id: %v, want InvalidArgument", err)
	}
}

// TestBindNewChatPools_RefusesAnInheritedSubagentModelTheChatPoolServes_Accounts_AC301513:
// a chat that picks its own main pool and inherits the session's subagent pool
// keeps that pool's model id as its subagent marker. If the chat's pool serves
// the same id, its main requests would be routed to the session's subagent pool,
// so the chat is refused and nothing is bound.
func TestBindNewChatPools_RefusesAnInheritedSubagentModelTheChatPoolServes_Accounts_AC301513(t *testing.T) {
	srv := poolServerWithResolver(t)
	anthropic := mustAddClaude(t, srv, "anthropic", []byte("oauth-blob"))
	if _, err := addClaude(srv, "c-1", profileBlobWithModels(t, "gamma", "https://c.example.com/anthropic", "sk-fake-c", agentcred.ModelMap{Default: "gamma-main", Haiku: "delta-id"})); err != nil {
		t.Fatal(err)
	}
	delta, err := addClaude(srv, "d-1", profileBlobWithModels(t, "delta", "https://d.example.com/anthropic", "sk-fake-d", agentcred.ModelMap{Default: "delta-id"}))
	if err != nil {
		t.Fatal(err)
	}
	str := func(s string) *string { return &s }
	srv.sessions = &sessionStoreFake{sess: &models.Session{
		ID: "s1", AgentName: "claude", AccountID: &anthropic.Id,
		SubagentPool: "delta", SubagentAccountID: &delta.Id, SubagentModel: "delta-id",
	}}
	ctx := context.Background()

	var p domain.CreateAgentChatParams
	err = srv.bindNewChatPools(ctx, &pb.RecordChatRequest{SessionId: "s1", Pool: str("gamma")}, "claude", "", &p)
	if codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "could not be told apart") || !strings.Contains(err.Error(), "subagent_pool") {
		t.Fatalf("err = %v, want InvalidArgument naming the collision and the way out", err)
	}
	if p.AccountID != nil {
		t.Fatalf("a refusal must not leave the chat bound to %v", *p.AccountID)
	}

	// The way out: choose the chat's subagent pool, or run subagents on its pool.
	for _, sub := range []string{"", models.AnthropicPool} {
		p = domain.CreateAgentChatParams{}
		if err := srv.bindNewChatPools(ctx, &pb.RecordChatRequest{SessionId: "s1", Pool: str("gamma"), SubagentPool: str(sub)}, "claude", "", &p); err != nil {
			t.Fatalf("explicit subagent pool %q: %v", sub, err)
		}
	}
	// A main pool that does not serve the inherited id is fine, as is no pool at all.
	p = domain.CreateAgentChatParams{}
	if err := srv.bindNewChatPools(ctx, &pb.RecordChatRequest{SessionId: "s1", Pool: str(models.AnthropicPool)}, "claude", "", &p); err != nil {
		t.Fatalf("Anthropic main with inherited vendor subagents: %v", err)
	}
	p = domain.CreateAgentChatParams{}
	if err := srv.bindNewChatPools(ctx, &pb.RecordChatRequest{SessionId: "s1"}, "claude", "", &p); err != nil {
		t.Fatalf("no pool: %v", err)
	}
	// The session's own subagent pool as the chat's main pool is the same collision.
	p = domain.CreateAgentChatParams{}
	if err := srv.bindNewChatPools(ctx, &pb.RecordChatRequest{SessionId: "s1", Pool: str("delta")}, "claude", "", &p); err == nil ||
		!strings.Contains(err.Error(), "already the main agent's pool") {
		t.Fatalf("the session's subagent pool as the chat's main pool: %v, want a refusal", err)
	}
}
