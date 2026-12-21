package session

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/recurser/bossalib/agentcred"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/account"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/rotation"
)

const companionPoolKey = "vendor-secret-key-never-in-env"

// companionPoolFixture is a Codex session whose Claude children were asked to
// run on the "zai" pool: one in-service vendor account, one Anthropic account.
type companionPoolFixture struct {
	*rotationFixture
	reg      *companionRegistrarFixture
	accounts map[string]*domain.AgentAccount
	picked   []string // pool names the picker was asked for
	pickID   string
}

func newCompanionPoolFixture(t *testing.T) *companionPoolFixture {
	t.Helper()
	f := &companionPoolFixture{rotationFixture: newRotationFixture(t), reg: &companionRegistrarFixture{}}
	f.accounts = map[string]*domain.AgentAccount{
		"zai-1":     {ID: "zai-1", Provider: domain.AgentAccountProviderClaude, UpstreamName: "zai"},
		"zai-2":     {ID: "zai-2", Provider: domain.AgentAccountProviderClaude, UpstreamName: "zai"},
		"anthropic": {ID: "anthropic", Provider: domain.AgentAccountProviderClaude},
	}
	f.pickID = "zai-1"
	profile, err := agentcred.NewUpstreamProfile(agentcred.UpstreamProfileInput{
		Name: "zai", BaseURL: "https://api.z.ai/api/anthropic", AuthScheme: agentcred.AuthSchemeBearer, APIKey: companionPoolKey,
		Models: agentcred.ModelMap{Default: "glm-5.1", Haiku: "glm-4.5-air"},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.materializer.profile = profile
	enableFailoverProxy(f.lc)
	f.lc.SetProxyPort(5555)
	f.lc.SetCompanionProxyRegistrar(f.reg)
	f.lc.SetAgentAccountGetter(func(_ context.Context, id string) (*domain.AgentAccount, error) {
		if a, ok := f.accounts[id]; ok {
			return a, nil
		}
		return nil, domain.ErrNotFound
	})
	f.lc.SetPoolAgentAccountResolver(func(_ context.Context, _, pool, _, _ string, _ time.Time) (string, error) {
		f.picked = append(f.picked, pool)
		return f.pickID, nil
	})
	f.lc.SetDefaultAgentAccountResolver(func(context.Context, string, string, time.Time) (string, error) {
		return "anthropic", nil
	})
	return f
}

func (f *companionPoolFixture) apply(t *testing.T, pool string, base map[string]string) (map[string]string, error) {
	t.Helper()
	sess := &models.Session{ID: f.sessionID, AgentName: "codex", SubagentPool: pool}
	return f.lc.ApplyCompanionProxyEnv(context.Background(), sess, "codex", base)
}

func assertNoKey(t *testing.T, env map[string]string) {
	t.Helper()
	for k, v := range env {
		if strings.Contains(v, companionPoolKey) {
			t.Fatalf("env %s carries the vendor key", k)
		}
	}
}

// TestCompanionPoolEnv_Accounts_AC301530: a Codex session's subagent pool binds
// its Claude children to a key of that pool and gives them the pool's model
// ids, never its key.
func TestCompanionPoolEnv_Accounts_AC301530(t *testing.T) {
	f := newCompanionPoolFixture(t)
	base := map[string]string{"CODEX_HOME": "/codex"}

	env, err := f.apply(t, "zai", base)

	if err != nil {
		t.Fatal(err)
	}
	if f.reg.account != "zai-1" || len(f.picked) != 1 || f.picked[0] != "zai" {
		t.Fatalf("bound %q after picks %v, want zai-1 from pool zai", f.reg.account, f.picked)
	}
	want := map[string]string{
		"ANTHROPIC_BASE_URL":             "http://127.0.0.1:5555/s/companion-path",
		"ANTHROPIC_API_KEY":              domain.SentinelAPIKey,
		"ANTHROPIC_DEFAULT_OPUS_MODEL":   "glm-5.1",
		"ANTHROPIC_DEFAULT_SONNET_MODEL": "glm-5.1",
		"ANTHROPIC_DEFAULT_HAIKU_MODEL":  "glm-4.5-air",
		"CODEX_HOME":                     "/codex",
	}
	for k, v := range want {
		if env[k] != v {
			t.Fatalf("env[%s] = %q, want %q", k, env[k], v)
		}
	}
	assertNoKey(t, env)
	if len(base) != 1 {
		t.Fatalf("base env was edited: %v", base)
	}
}

// TestCompanionPoolEnv_Accounts_AC301530 (binding kept): a respawn keeps the
// key rotation moved the children to, and replaces a binding that is no longer
// an in-service key of the pool.
func TestCompanionPoolBindingFollowsThePool_Accounts_AC301530(t *testing.T) {
	cases := []struct {
		name  string
		bound string
		edit  func(f *companionPoolFixture)
		want  string
	}{
		{name: "in-service key stays", bound: "zai-2", want: "zai-2"},
		{name: "removed key is replaced", bound: "gone", want: "zai-1"},
		{name: "disabled key is replaced", bound: "zai-2", want: "zai-1", edit: func(f *companionPoolFixture) {
			f.accounts["zai-2"].Status = domain.AgentAccountStatusDisabled
		}},
		{name: "an Anthropic binding is replaced by the pool", bound: "anthropic", want: "zai-1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newCompanionPoolFixture(t)
			f.reg.account = tc.bound
			if tc.edit != nil {
				tc.edit(f)
			}
			if _, err := f.apply(t, "zai", nil); err != nil {
				t.Fatal(err)
			}
			if f.reg.account != tc.want {
				t.Fatalf("bound %q, want %q", f.reg.account, tc.want)
			}
		})
	}
}

// TestCompanionPoolEnvFailsClosed_Accounts_AC301531: a pool with no usable key
// still gives the children the proxy, bound to nothing, so they get its own 401
// and never an Anthropic login or default account; with no proxy the spawn is
// refused.
func TestCompanionPoolEnvFailsClosed_Accounts_AC301531(t *testing.T) {
	t.Run("no usable key", func(t *testing.T) {
		f := newCompanionPoolFixture(t)
		f.pickID = ""
		f.reg.account = "anthropic"

		env, err := f.apply(t, "zai", map[string]string{"HOME": "/h"})

		if err != nil {
			t.Fatalf("an empty pool must not stop the parent agent: %v", err)
		}
		if env["ANTHROPIC_BASE_URL"] == "" || env["ANTHROPIC_API_KEY"] != domain.SentinelAPIKey || env["ANTHROPIC_DEFAULT_OPUS_MODEL"] != "" {
			t.Fatalf("env = %v, want the proxy overlay without a model map", env)
		}
		if f.reg.account != "" {
			t.Fatalf("bound %q, want the stale Anthropic binding cleared", f.reg.account)
		}
		bearer, err := f.lc.currentCompanionBearer(context.Background(), f.sessionID)
		if !bearer.IsZero() || !errors.Is(err, domain.ErrUpstreamAuthAbsent) {
			t.Fatalf("bearer = %v, %v; want the definite absence the proxy answers with its own 401", bearer, err)
		}
	})
	t.Run("no proxy", func(t *testing.T) {
		f := newCompanionPoolFixture(t)
		f.lc.SetProxyPort(0)
		env, err := f.apply(t, "zai", nil)
		if err == nil || env != nil || !account.IsInjectionUndetermined(err) {
			t.Fatalf("env=%v err=%v, want a refused spawn", env, err)
		}
		if !strings.Contains(err.Error(), "pool zai") {
			t.Fatalf("err %q does not name the pool", err)
		}
	})
	t.Run("no proxy and no pool is left alone", func(t *testing.T) {
		f := newCompanionPoolFixture(t)
		f.lc.SetProxyPort(0)
		base := map[string]string{"HOME": "/h"}
		env, err := f.apply(t, "", base)
		if err != nil || len(env) != 1 {
			t.Fatalf("env=%v err=%v, want the base env", env, err)
		}
	})
}

// TestCompanionAnthropicPoolIsTheDefault_Accounts_AC301530: naming anthropic, or
// no pool, binds the default Anthropic account and adds no model ids.
func TestCompanionAnthropicPoolIsTheDefault_Accounts_AC301530(t *testing.T) {
	for _, pool := range []string{"", models.AnthropicPool} {
		f := newCompanionPoolFixture(t)
		f.materializer.profile = nil
		env, err := f.apply(t, pool, nil)
		if err != nil || f.reg.account != "anthropic" || len(f.picked) != 0 || env["ANTHROPIC_DEFAULT_OPUS_MODEL"] != "" {
			t.Fatalf("pool %q: env=%v err=%v bound=%q picks=%v", pool, env, err, f.reg.account, f.picked)
		}
	}
}

// TestCompanionPoolFailoverNamesThePool_Accounts_AC301531: a rotation of the
// children's key is audited under the pool and moves only the companion binding.
func TestCompanionPoolFailoverNamesThePool_Accounts_AC301531(t *testing.T) {
	f := newCompanionPoolFixture(t)
	f.reg.account = "zai-1"
	f.binding.binding = RotationBinding{CappedAccountID: "zai-1", Provider: "claude", RotationCapable: true}
	f.decider.outcome = rotation.Outcome{Kind: rotation.OutcomeRotate, NextAccount: f.accounts["zai-2"]}
	store := &captureAuditStore{}
	f.lc.SetRotationRecorder(rotation.NewRecorder(store, f.lc.logger))
	target := domain.ProxyTargetForCompanion(f.sessionID)

	res, err := f.lc.PrepareFailover(context.Background(), target, 429)
	if err != nil || !res.Rotate || res.Pool != "zai" {
		t.Fatalf("prepare = %+v, %v; want a rotation labelled pool zai", res, err)
	}
	if err := f.lc.CommitFailover(context.Background(), target, res); err != nil {
		t.Fatal(err)
	}
	events := store.all()
	if f.reg.account != "zai-2" || len(events) != 1 || !strings.Contains(events[0].Detail, "pool zai") {
		t.Fatalf("bound %q, audit %+v", f.reg.account, events)
	}
}
