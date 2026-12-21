package main

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/account"
	"github.com/recurser/bossd/internal/accountwiring"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
)

// companionPoolKeys are every vendor key the e2e daemons hold; none may appear
// in a spawn env.
var companionPoolKeys = []string{"key-one", "key-two"}

// newCompanionDaemon is the production failover chain plus the two things a
// Codex session's Claude children need: the companion registrar and the
// resolvers that bind a child to a default or a pool account. An Anthropic
// account is always registered, so "Anthropic saw nothing" is never because
// there was nothing to fall back to.
func newCompanionDaemon(t *testing.T) *e2eDaemon {
	t.Helper()
	d := newE2EDaemon(t)
	resolver := account.NewResolver(accountwiring.NewRegistry(d.accounts), nil, zerolog.Nop())
	d.lc.SetDefaultAgentAccountResolver(resolver.DefaultAgentAccountID)
	d.lc.SetPoolAgentAccountResolver(resolver.PickInPool)
	d.lc.SetCompanionProxyRegistrar(d.proxy)
	d.addAccount(t, "work", "", "", []byte("sk-ant-oat01-anthropic"))
	return d
}

func (d *e2eDaemon) codexSession(t *testing.T, pool string) *models.Session {
	t.Helper()
	s, err := d.sessions.Create(d.ctx, db.CreateSessionParams{
		RepoID: d.repoID, Title: "codex", WorktreePath: t.TempDir(), BranchName: "feat/codex", BaseBranch: "main",
		AgentName: "codex", Subagent: models.SubagentBinding{Pool: pool},
	})
	if err != nil {
		t.Fatalf("create codex session: %v", err)
	}
	return s
}

// spawnEnv is the env a (re)spawn of the session's Codex gives its Claude children.
func (d *e2eDaemon) spawnEnv(t *testing.T, sessionID string) map[string]string {
	t.Helper()
	sess, err := d.sessions.Get(d.ctx, sessionID)
	if err != nil {
		t.Fatalf("get session: %v", err)
	}
	env, err := d.lc.ApplyCompanionProxyEnv(d.ctx, sess, "codex", map[string]string{"CODEX_HOME": "/codex"})
	if err != nil {
		t.Fatalf("ApplyCompanionProxyEnv: %v", err)
	}
	for k, v := range env {
		for _, key := range companionPoolKeys {
			if strings.Contains(v, key) {
				t.Fatalf("spawn env %s carries vendor key %q", k, key)
			}
		}
	}
	return env
}

// child posts a Messages request the way `claude -p` does under env.
func (d *e2eDaemon) child(t *testing.T, env map[string]string, model string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, env["ANTHROPIC_BASE_URL"]+"/v1/messages",
		strings.NewReader(`{"model":"`+model+`","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("x-api-key", env["ANTHROPIC_API_KEY"])
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("child request: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func (d *e2eDaemon) companionAccount(sessionID string) string {
	id, _ := d.proxy.CompanionAgentAccount(sessionID)
	return id
}

func authsOf(hits []e2eHit) []string {
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = h.auth + "|" + h.model
	}
	return out
}

func TestCompanionPoolE2E_childReachesTheVendorAndTheKeyStaysOutOfTheEnv_Accounts_AC301530(t *testing.T) {
	d := newCompanionDaemon(t)
	ds := d.addProfileAccount(t, "ds-1", "key-two")
	sess := d.codexSession(t, "deepseek")

	env := d.spawnEnv(t, sess.ID)

	if env["ANTHROPIC_API_KEY"] != domain.SentinelAPIKey || env["CODEX_HOME"] != "/codex" {
		t.Fatalf("env = %v, want the sentinel overlay on the agent's own env", env)
	}
	if env["ANTHROPIC_DEFAULT_OPUS_MODEL"] != "deepseek-reasoner" || env["ANTHROPIC_DEFAULT_SONNET_MODEL"] != "deepseek-chat" || env["ANTHROPIC_DEFAULT_HAIKU_MODEL"] != "deepseek-chat" {
		t.Fatalf("model env = %v, want the pool's ids", env)
	}
	if got := d.companionAccount(sess.ID); got != ds {
		t.Fatalf("children bound to %q, want the pool's key %q", got, ds)
	}
	// An Anthropic-named tier and an id taken from the env both land on the vendor's ids.
	for _, model := range []string{"claude-opus-4-1", env["ANTHROPIC_DEFAULT_OPUS_MODEL"]} {
		if status := d.child(t, env, model); status != http.StatusOK {
			t.Fatalf("child status for %s = %d, want the vendor's 200", model, status)
		}
	}

	vendor, anthropic := d.upstream.snapshot()
	t.Logf("vendor %v anthropic %d", authsOf(vendor), len(anthropic))
	want := []string{"Bearer key-two|deepseek-reasoner", "Bearer key-two|deepseek-reasoner"}
	if got := authsOf(vendor); len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("vendor saw %v, want %v", got, want)
	}
	if len(anthropic) != 0 {
		t.Fatalf("Anthropic saw %d requests, want 0", len(anthropic))
	}
}

// The control that keeps "Anthropic saw nothing" from being vacuous: the same
// daemon sends a session with no pool to Anthropic, as before.
func TestCompanionPoolE2E_noPoolStillUsesAnthropic_Accounts_AC30(t *testing.T) {
	d := newCompanionDaemon(t)
	d.addProfileAccount(t, "ds-1", "key-two")
	sess := d.codexSession(t, "")

	env := d.spawnEnv(t, sess.ID)

	if env["ANTHROPIC_DEFAULT_OPUS_MODEL"] != "" {
		t.Fatalf("an unpooled child got model ids %v", env)
	}
	if status := d.child(t, env, "claude-opus-4-1"); status != http.StatusOK {
		t.Fatalf("child status = %d", status)
	}
	vendor, anthropic := d.upstream.snapshot()
	if len(vendor) != 0 || len(anthropic) != 1 || anthropic[0].auth != "Bearer sk-ant-oat01-anthropic" {
		t.Fatalf("vendor saw %d, Anthropic saw %v; want 0 and the work account's bearer", len(vendor), authsOf(anthropic))
	}
}

func TestCompanionPoolE2E_rotationStaysInsideThePool_Accounts_AC301531(t *testing.T) {
	d := newCompanionDaemon(t)
	d.addProfileAccount(t, "ds-1", "key-one") // limited by the stub
	sess := d.codexSession(t, "deepseek")
	env := d.spawnEnv(t, sess.ID)
	ds2 := d.addProfileAccount(t, "ds-2", "key-two")

	first := d.child(t, env, "claude-sonnet-4-5")
	second := d.child(t, env, "claude-sonnet-4-5")

	vendor, anthropic := d.upstream.snapshot()
	t.Logf("statuses %d %d, vendor %v, anthropic %d", first, second, authsOf(vendor), len(anthropic))
	if first != http.StatusOK || second != http.StatusOK {
		t.Fatalf("statuses %d, %d; want the replay's 200 and then the sticky key's 200", first, second)
	}
	want := []string{"Bearer key-one|deepseek-chat", "Bearer key-two|deepseek-chat", "Bearer key-two|deepseek-chat"}
	got := authsOf(vendor)
	if len(got) != len(want) {
		t.Fatalf("vendor saw %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("vendor saw %v, want %v", got, want)
		}
	}
	if len(anthropic) != 0 {
		t.Fatalf("Anthropic saw %d requests, want 0", len(anthropic))
	}
	if got := d.companionAccount(sess.ID); got != ds2 {
		t.Fatalf("children bound to %q after rotation, want %q", got, ds2)
	}
	after, err := d.sessions.Get(d.ctx, sess.ID)
	if err != nil || after.AccountID != nil || after.SubagentPool != "deepseek" {
		t.Fatalf("session row = account %v pool %q, %v; want it untouched by the children's rotation", after.AccountID, after.SubagentPool, err)
	}
}

func TestCompanionPoolE2E_exhaustedPoolReachesTheChildAndNeverAnthropic_Accounts_AC301531(t *testing.T) {
	d := newCompanionDaemon(t)
	ds1 := d.addProfileAccount(t, "ds-1", "key-one")
	sess := d.codexSession(t, "deepseek")
	env := d.spawnEnv(t, sess.ID)

	status := d.child(t, env, "claude-sonnet-4-5")

	vendor, anthropic := d.upstream.snapshot()
	t.Logf("status %d vendor %v anthropic %d", status, authsOf(vendor), len(anthropic))
	if status != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want the vendor's 429", status)
	}
	if len(vendor) != 1 || len(anthropic) != 0 {
		t.Fatalf("vendor saw %d and Anthropic %d requests, want 1 and 0", len(vendor), len(anthropic))
	}
	if got := d.companionAccount(sess.ID); got != ds1 {
		t.Fatalf("children bound to %q, want them left on %q", got, ds1)
	}
}

func TestCompanionPoolE2E_removedAccountGetsALocal401_Accounts_AC301531(t *testing.T) {
	d := newCompanionDaemon(t)
	ds1 := d.addProfileAccount(t, "ds-1", "key-two")
	sess := d.codexSession(t, "deepseek")
	env := d.spawnEnv(t, sess.ID)
	if err := d.accounts.Delete(d.ctx, ds1); err != nil {
		t.Fatalf("delete: %v", err)
	}

	status := d.child(t, env, "claude-sonnet-4-5")

	vendor, anthropic := d.upstream.snapshot()
	if status != http.StatusUnauthorized || len(vendor) != 0 || len(anthropic) != 0 {
		t.Fatalf("status %d, vendor %d, anthropic %d; want the proxy's own 401 and nothing forwarded", status, len(vendor), len(anthropic))
	}
}

// A respawn is where a recoverable state is repaired and an unrecoverable one
// stays closed: with another key in the pool the children move to it, and with
// none they get the proxy's 401, not the Anthropic account that is right there.
func TestCompanionPoolE2E_respawnRebindsInsideThePoolOrStaysClosed_Accounts_AC301531(t *testing.T) {
	d := newCompanionDaemon(t)
	ds1 := d.addProfileAccount(t, "ds-1", "key-two")
	sess := d.codexSession(t, "deepseek")
	d.spawnEnv(t, sess.ID)
	ds2 := d.addProfileAccount(t, "ds-2", "key-two")
	if err := d.accounts.Delete(d.ctx, ds1); err != nil {
		t.Fatalf("delete ds-1: %v", err)
	}

	env := d.spawnEnv(t, sess.ID)

	if got := d.companionAccount(sess.ID); got != ds2 {
		t.Fatalf("children bound to %q after the respawn, want %q", got, ds2)
	}
	if status := d.child(t, env, "claude-opus-4-1"); status != http.StatusOK {
		t.Fatalf("status = %d, want the vendor's 200", status)
	}

	if err := d.accounts.Delete(d.ctx, ds2); err != nil {
		t.Fatalf("delete ds-2: %v", err)
	}
	env = d.spawnEnv(t, sess.ID)
	if env["ANTHROPIC_BASE_URL"] == "" {
		t.Fatalf("env = %v, want the proxy overlay so the children are refused", env)
	}
	before, _ := d.upstream.snapshot()
	status := d.child(t, env, "claude-opus-4-1")
	vendor, anthropic := d.upstream.snapshot()
	if status != http.StatusUnauthorized || len(vendor) != len(before) || len(anthropic) != 0 {
		t.Fatalf("status %d, vendor %d (was %d), anthropic %d; want a local 401 and nothing forwarded", status, len(vendor), len(before), len(anthropic))
	}
}
