package session

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/rotation"
)

// subagentSessionStore adds the in-memory SetSubagentAgentAccountID the real store
// has, honoring its pool guard.
type subagentSessionStore struct{ *mockSessionStore }

func (s subagentSessionStore) SetSubagentBinding(_ context.Context, id string, b models.SubagentBinding) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.sessions[id]
	sess.SubagentPool, sess.SubagentModel = b.Pool, b.Model
	sess.SubagentAccountID = nil
	if b.AccountID != "" {
		sess.SubagentAccountID = &b.AccountID
	}
	return nil
}

func (s subagentSessionStore) SetSubagentAgentAccountID(_ context.Context, id, pool, accountID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.sessions[id]
	if sess == nil || sess.SubagentPool != pool {
		return false, nil
	}
	sess.SubagentAccountID = &accountID
	return true, nil
}

func claudeSessionWithSubagents() *models.Session {
	return &models.Session{
		ID: "sess-1", AgentName: "claude", AccountID: stringPtr("acct-main"),
		SubagentPool: "deepseek", SubagentAccountID: stringPtr("ds-1"), SubagentModel: "deepseek-chat",
	}
}

// TestEffectiveSubagentBinding_Accounts_AC301511: a chat's own binding wins
// (including an explicit "same as main"), an unset chat follows its session,
// and a non-Claude agent never carries one.
func TestEffectiveSubagentBinding_Accounts_AC301511(t *testing.T) {
	sess := claudeSessionWithSubagents()
	chatPool := "zai"
	cases := []struct {
		name string
		sess *models.Session
		chat *domain.AgentChat
		want string
	}{
		{"session binding for the session itself", sess, nil, "deepseek"},
		{"chat without its own binding inherits the session's", sess, &domain.AgentChat{AgentName: "claude"}, "deepseek"},
		{"chat's own binding wins", sess, &domain.AgentChat{AgentName: "claude", SubagentPool: &chatPool, SubagentModel: "glm"}, "zai"},
		{"explicit same-as-main beats the session's", sess, &domain.AgentChat{AgentName: "claude", SubagentPool: stringPtr("")}, ""},
		{"codex chat inside a claude session gets none", sess, &domain.AgentChat{AgentName: "codex"}, ""},
		{"codex session gets none", &models.Session{AgentName: "codex", SubagentPool: "deepseek", SubagentModel: "m"}, nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := effectiveSubagentBinding(tc.sess, tc.chat).Pool; got != tc.want {
				t.Fatalf("pool = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestApplySubagentEnv_Accounts_AC301511: the spawn env carries the pool's
// model id for the launch edge and nothing of the pool's credential, and a
// binding with no proxy in front of the spawn is refused.
func TestApplySubagentEnv_Accounts_AC301511(t *testing.T) {
	lc := &Lifecycle{logger: zerolog.Nop()}
	proxied := applyFailoverProxyOverlay("http://127.0.0.1:9/s/tok", map[string]string{claudeOAuthTokenEnvKey: "main-token"})

	env, err := lc.ApplySubagentEnv(claudeSessionWithSubagents(), nil, proxied)
	if err != nil {
		t.Fatalf("ApplySubagentEnv: %v", err)
	}
	if env[domain.SubagentModelEnvKey] != "deepseek-chat" {
		t.Fatalf("marker = %q, want the pool's model id", env[domain.SubagentModelEnvKey])
	}
	if _, polluted := proxied[domain.SubagentModelEnvKey]; polluted {
		t.Fatal("the caller's env map was mutated")
	}
	for k, v := range env {
		if strings.Contains(v, "ds-1") || strings.Contains(strings.ToLower(k), "subagent_account") {
			t.Fatalf("env %s=%s leaks the subagent account", k, v)
		}
	}

	if _, err := lc.ApplySubagentEnv(claudeSessionWithSubagents(), nil, map[string]string{claudeOAuthTokenEnvKey: "main-token"}); err == nil {
		t.Fatal("an unproxied spawn with a subagent pool must be refused")
	}

	unbound := &models.Session{ID: "s", AgentName: "claude"}
	got, err := lc.ApplySubagentEnv(unbound, nil, proxied)
	if err != nil || len(got) != len(proxied) {
		t.Fatalf("no binding must leave the env alone, got %v, %v", got, err)
	}
}

func subagentLifecycle(t *testing.T) (*rotationFixture, *models.Session) {
	t.Helper()
	f := newRotationFixture(t)
	sess := f.sessions.sessions[f.sessionID]
	sess.AccountID = stringPtr("acct-main")
	sess.SubagentPool, sess.SubagentAccountID, sess.SubagentModel = "deepseek", stringPtr("ds-1"), "deepseek-chat"
	f.lc.sessions = subagentSessionStore{f.sessions}
	enableFailoverProxy(f.lc)
	return f, sess
}

// TestSubagentRoute_Accounts_AC301507: only the pool's exact model id selects
// the subagent key; unbound targets, other ids and companions stay on main, and
// a read failure is an error, never a guess.
func TestSubagentRoute_Accounts_AC301507(t *testing.T) {
	f, sess := subagentLifecycle(t)
	ctx := context.Background()
	model := func(m string) func() string { return func() string { return m } }

	got, err := f.lc.SubagentRoute(ctx, f.sessionID, model("deepseek-chat"))
	if err != nil || got != domain.ProxyTargetForSubagent(f.sessionID) {
		t.Fatalf("pool model: %q, %v; want the subagent key", got, err)
	}
	for _, m := range []string{"claude-opus-4-1", "claude-sonnet-4-5", "deepseek-chat-2", ""} {
		if got, err := f.lc.SubagentRoute(ctx, f.sessionID, model(m)); err != nil || got != f.sessionID {
			t.Fatalf("model %q: %q, %v; want the main key", m, got, err)
		}
	}
	companion := domain.ProxyTargetForCompanion("c-1")
	if got, _ := f.lc.SubagentRoute(ctx, companion, model("deepseek-chat")); got != companion {
		t.Fatalf("companion routed to %q", got)
	}

	sess.SubagentPool, sess.SubagentAccountID, sess.SubagentModel = "", nil, ""
	called := false
	if got, _ := f.lc.SubagentRoute(ctx, f.sessionID, func() string { called = true; return "deepseek-chat" }); got != f.sessionID {
		t.Fatalf("unbound session routed to %q", got)
	}
	if called {
		t.Fatal("an unbound target's body must never be parsed")
	}

	if _, err := f.lc.SubagentRoute(ctx, "no-such-session", model("deepseek-chat")); err == nil {
		t.Fatal("a failed binding read must fail the request closed")
	}
}

// TestSubagentFailover_RotatesInPoolAndLeavesMainAlone_Accounts_AC301508: the
// rotation is decided from the subagent account (so the engine's same-pool rule
// applies), commits to the subagent column only, and audits the pool.
func TestSubagentFailover_RotatesInPoolAndLeavesMainAlone_Accounts_AC301508(t *testing.T) {
	f, sess := subagentLifecycle(t)
	store := &captureAuditStore{}
	f.lc.SetRotationRecorder(rotation.NewRecorder(store, zerolog.Nop()))
	f.binding.binding = RotationBinding{CappedAccountID: "ds-1", Provider: "claude", RotationCapable: true}
	f.decider.outcome = rotation.Outcome{
		Kind:        rotation.OutcomeRotate,
		NextAccount: &domain.AgentAccount{ID: "ds-2", Provider: domain.AgentAccountProviderClaude, UpstreamName: "deepseek"},
	}
	key := domain.ProxyTargetForSubagent(f.sessionID)

	res, err := f.lc.PrepareFailover(context.Background(), key, 429)
	if err != nil || !res.Rotate {
		t.Fatalf("PrepareFailover: %+v, %v", res, err)
	}
	if f.binding.lastSession == nil || f.binding.lastSession.AccountID == nil || *f.binding.lastSession.AccountID != "ds-1" {
		t.Fatalf("the rotation was decided from %+v, want the subagent account ds-1", f.binding.lastSession)
	}
	if res.NextAccountID != "ds-2" || res.Pool != "deepseek" {
		t.Fatalf("result = %+v, want ds-2 in pool deepseek", res)
	}

	if err := f.lc.CommitFailover(context.Background(), key, res); err != nil {
		t.Fatalf("CommitFailover: %v", err)
	}
	if sess.SubagentAccountID == nil || *sess.SubagentAccountID != "ds-2" {
		t.Fatalf("subagent account = %v, want ds-2", sess.SubagentAccountID)
	}
	if *sess.AccountID != "acct-main" {
		t.Fatalf("main account moved to %q", *sess.AccountID)
	}
	events := store.all()
	if len(events) != 1 || !strings.Contains(events[0].Detail, "subagent pool deepseek") {
		t.Fatalf("audit = %+v, want one event naming the pool", events)
	}
}

// TestSubagentCommit_IgnoresARebindToAnotherPool_Accounts_AC301508: a replay
// that finishes after the operator re-pointed the subagent pool must not write
// the old pool's account over the new binding.
func TestSubagentCommit_IgnoresARebindToAnotherPool_Accounts_AC301508(t *testing.T) {
	f, sess := subagentLifecycle(t)
	key := domain.ProxyTargetForSubagent(f.sessionID)
	res := domain.FailoverResult{Rotate: true, NextAccountID: "ds-2", Pool: "deepseek", Provider: "claude"}

	sess.SubagentPool, sess.SubagentAccountID = "zai", stringPtr("zai-1")
	// The commit reports the lost race, so the proxy never caches the old pool's key.
	if err := f.lc.CommitFailover(context.Background(), key, res); !errors.Is(err, domain.ErrFailoverSuperseded) {
		t.Fatalf("CommitFailover = %v, want ErrFailoverSuperseded", err)
	}
	if *sess.SubagentAccountID != "zai-1" {
		t.Fatalf("subagent account overwritten with %q", *sess.SubagentAccountID)
	}
}

// TestCurrentSubagentUpstream_Accounts_AC301509: the subagent key resolves the
// subagent account's credential, an unbound pool and a removed account are
// definite absences, and an account of another pool is never served.
func TestCurrentSubagentUpstream_Accounts_AC301509(t *testing.T) {
	f, sess := subagentLifecycle(t)
	f.materializer.env = map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "sub-token"}
	accounts := map[string]*domain.AgentAccount{
		"ds-1":  {ID: "ds-1", Provider: domain.AgentAccountProviderClaude, UpstreamName: "deepseek"},
		"zai-1": {ID: "zai-1", Provider: domain.AgentAccountProviderClaude, UpstreamName: "zai"},
	}
	f.lc.SetAgentAccountGetter(func(_ context.Context, id string) (*domain.AgentAccount, error) {
		if a, ok := accounts[id]; ok {
			return a, nil
		}
		return nil, domain.ErrNotFound
	})
	key := domain.ProxyTargetForSubagent(f.sessionID)

	// Unbound subagent account.
	sess.SubagentAccountID = nil
	if _, err := f.lc.CurrentUpstream(context.Background(), key); !errors.Is(err, domain.ErrUpstreamAuthAbsent) {
		t.Fatalf("unbound pool: %v, want ErrUpstreamAuthAbsent", err)
	}
	// Removed account.
	sess.SubagentAccountID = stringPtr("gone")
	if _, err := f.lc.CurrentUpstream(context.Background(), key); !errors.Is(err, domain.ErrUpstreamAuthAbsent) {
		t.Fatalf("removed account: %v, want ErrUpstreamAuthAbsent", err)
	}
	// An account of another pool than the one the session names.
	sess.SubagentAccountID = stringPtr("zai-1")
	if _, err := f.lc.CurrentUpstream(context.Background(), key); !errors.Is(err, domain.ErrUpstreamAuthAbsent) {
		t.Fatalf("cross-pool account: %v, want ErrUpstreamAuthAbsent", err)
	}
}

// TestSynthesizeSpawnChat_Accounts_AC301511: a respawn resolves its env from a
// chat view built before the row exists; it must carry the resumed chat's own
// subagent binding even when the chat has no account of its own, and be absent
// when the chat binds neither.
func TestSynthesizeSpawnChat_Accounts_AC301511(t *testing.T) {
	acct := "acct-1"
	pool := "zai"
	subAcct := "zai-1"
	resumed := &domain.AgentChat{SubagentPool: &pool, SubagentAccountID: &subAcct, SubagentModel: "glm-5.1"}

	got := synthesizeSpawnChat("s", "a", "claude", nil, false, spawnSubagentBinding(resumed, nil))
	if got == nil || got.SubagentPool == nil || *got.SubagentPool != "zai" || got.SubagentModel != "glm-5.1" || got.AccountID != nil {
		t.Fatalf("a chat with only a subagent binding = %+v", got)
	}
	got = synthesizeSpawnChat("s", "a", "claude", &acct, true, spawnSubagentBinding(&domain.AgentChat{}, nil))
	if got == nil || got.AccountID == nil || *got.AccountID != acct || got.SubagentPool != nil {
		t.Fatalf("a chat with only an account = %+v", got)
	}
	if got := synthesizeSpawnChat("s", "a", "claude", nil, false, spawnSubagentBinding(&domain.AgentChat{}, nil)); got != nil {
		t.Fatalf("a chat that binds neither must give no view, got %+v", got)
	}
	if got := synthesizeSpawnChat("s", "a", "claude", nil, false, spawnSubagentBinding(nil, nil)); got != nil {
		t.Fatalf("a nil resumed chat must give no view, got %+v", got)
	}
}

// TestResolveAccountEnvForChat_OwnSubagentPoolKeysTheChatTarget_Accounts_AC301511:
// a chat that owns a subagent pool but no account must not get the session's
// target. That target reads the subagent binding off the session row, so the
// chat's subagent requests would be signed with the main binding. The chat's
// target carries the session's account as its main binding, so it still follows
// the session when the session moves.
func TestResolveAccountEnvForChat_OwnSubagentPoolKeysTheChatTarget_Accounts_AC301511(t *testing.T) {
	lc := &Lifecycle{logger: zerolog.Nop()}
	lc.SetAgentAccountEnvResolver(accountKeyedEnvResolver{})
	enableFailoverProxy(lc)
	lc.SetProxyPort(switchProxyPort)
	lc.SetProxyRegistrar(&targetRecordingRegistrar{})
	sess := &models.Session{ID: "s1", AgentName: "claude", AccountID: stringPtr("acct-7")}
	chat := &domain.AgentChat{
		SessionID: "s1", AgentSessionID: "agent-9", AgentName: "claude",
		SubagentPool: stringPtr("vendor-a"), SubagentAccountID: stringPtr("vendor-a-1"), SubagentModel: "model-a",
	}

	env, err := lc.resolveAccountEnvForChat(context.Background(), sess, chat)
	if err != nil {
		t.Fatalf("resolveAccountEnvForChat: %v", err)
	}

	if want := wantChatProxyURL("agent-9", "acct-7"); env["ANTHROPIC_BASE_URL"] != want {
		t.Errorf("ANTHROPIC_BASE_URL = %q, want the chat target %q", env["ANTHROPIC_BASE_URL"], want)
	}
	if env[domain.SubagentModelEnvKey] != "model-a" {
		t.Errorf("subagent marker = %q, want the chat's own model", env[domain.SubagentModelEnvKey])
	}

	// A chat that only says "same pool as the main agent" owns nothing: it keeps
	// the session target.
	same := &domain.AgentChat{SessionID: "s1", AgentSessionID: "agent-9", AgentName: "claude", SubagentPool: stringPtr("")}
	env, err = lc.resolveAccountEnvForChat(context.Background(), sess, same)
	if err != nil {
		t.Fatalf("resolveAccountEnvForChat: %v", err)
	}
	if want := wantSessionProxyURL("s1"); env["ANTHROPIC_BASE_URL"] != want {
		t.Errorf("ANTHROPIC_BASE_URL = %q, want the session target %q", env["ANTHROPIC_BASE_URL"], want)
	}
}

// TestRetargetChatProxyToken_OwnSubagentPoolMovesTheToken_Accounts_AC301511: a
// resume that rekeys a chat whose target was chat-scoped only for its subagent
// pool moves the token, carrying the session's account as the fallback.
func TestRetargetChatProxyToken_OwnSubagentPoolMovesTheToken_Accounts_AC301511(t *testing.T) {
	reg := &recordingRegistrar{}
	lc := &Lifecycle{logger: zerolog.Nop(), proxyRegistrar: reg}
	sess := &models.Session{ID: "s1", AgentName: "claude", AccountID: stringPtr("acct-7")}
	chat := &domain.AgentChat{
		SessionID: "s1", AgentSessionID: "agent-old", AgentName: "claude",
		SubagentPool: stringPtr("vendor-a"), SubagentModel: "model-a",
	}

	lc.retargetChatProxyToken(sess, chat, "agent-old", "agent-new")

	want := []adoptCall{{kind: "retarget", token: "agent-old", sessionID: "s1", agentSessionID: "agent-new", accountID: "acct-7"}}
	if got := reg.got(); len(got) != 1 || got[0] != want[0] {
		t.Fatalf("registrar calls = %+v, want %+v", got, want)
	}
}
