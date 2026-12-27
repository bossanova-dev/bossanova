package accountwiring

import (
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/agentcred"
	"github.com/recurser/bossd/internal/adapter/credmaterialize"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/rotation"
)

const profileKey = "sk-vendor-secret"

func newProfileMaterializer(t *testing.T) (*materializerAdapter, *fakeRotationClient) {
	t.Helper()
	return newProfileMaterializerInPool(t, "deepseek")
}

// newProfileMaterializerInPool stores a deepseek profile on an account row whose
// pool column is pool.
func newProfileMaterializerInPool(t *testing.T, pool string) (*materializerAdapter, *fakeRotationClient) {
	t.Helper()
	return newMaterializerForProfile(t, pool, agentcred.UpstreamProfileInput{
		Name: "deepseek", BaseURL: "https://api.deepseek.com/anthropic", AuthScheme: agentcred.AuthSchemeXAPIKey,
		APIKey: profileKey, Models: agentcred.ModelMap{Default: "deepseek-chat", Opus: "deepseek-reasoner"},
	})
}

func newMaterializerForProfile(t *testing.T, pool string, in agentcred.UpstreamProfileInput) (*materializerAdapter, *fakeRotationClient) {
	t.Helper()
	profile, err := agentcred.NewUpstreamProfile(in)
	if err != nil {
		t.Fatalf("NewUpstreamProfile: %v", err)
	}
	blob, err := profile.Blob()
	if err != nil {
		t.Fatalf("Blob: %v", err)
	}
	acct := newClaudeAccount()
	acct.UpstreamName = pool
	client := &fakeRotationClient{supports: true, env: map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "oauth"}}
	m := NewMaterializer(
		agent.NewClients(map[string]agent.RunnerClient{"claude": client}),
		&spyStore{accounts: map[string]*domain.AgentAccount{"a1": acct}},
		&fakeCreds{blob: blob},
		zerolog.Nop(),
	).(*materializerAdapter)
	return m, client
}

func TestMaterializeProfileAccount_spawnEnvMapsAliasesAndOmitsTheKey_Accounts_AC301501(t *testing.T) {
	m, client := newProfileMaterializer(t)

	env, err := m.MaterializeAgentAccount(context.Background(), "a1")
	if err != nil {
		t.Fatalf("MaterializeAgentAccount: %v", err)
	}

	want := map[string]string{
		domain.UpstreamProfileEnvKey:     "deepseek",
		"ANTHROPIC_DEFAULT_OPUS_MODEL":   "deepseek-reasoner",
		"ANTHROPIC_DEFAULT_SONNET_MODEL": "deepseek-chat",
		"ANTHROPIC_DEFAULT_HAIKU_MODEL":  "deepseek-chat",
	}
	if !maps.Equal(env, want) {
		t.Fatalf("env = %v, want %v", env, want)
	}
	for k, v := range env {
		if strings.Contains(v, profileKey) {
			t.Fatalf("spawn env %s carries the vendor key", k)
		}
	}
	if client.matCalls != 0 {
		t.Fatalf("the Claude plugin was handed the profile blob %d times, want 0", client.matCalls)
	}
}

func TestUpstreamAuth_returnsTheProfileForAProfileAccount(t *testing.T) {
	m, _ := newProfileMaterializer(t)

	auth, err := m.UpstreamAuth(context.Background(), "a1")
	if err != nil {
		t.Fatalf("UpstreamAuth: %v", err)
	}
	p := auth.Profile()
	if p == nil {
		t.Fatalf("UpstreamAuth = %v, want the deepseek profile", auth)
	}
	if p.APIKey.Reveal() != profileKey || p.BaseURL.String() != "https://api.deepseek.com/anthropic" ||
		p.Scheme != agentcred.AuthSchemeXAPIKey || auth.OAuthToken() != "" {
		t.Fatalf("profile = %s %s %s, oauth %q", p.Name, p.BaseURL, p.Scheme, auth.OAuthToken())
	}
}

func TestUpstreamAuth_returnsTheBearerForAnOAuthAccount(t *testing.T) {
	client := &fakeRotationClient{supports: true, env: map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "oauth-token"}}
	m := NewMaterializer(
		agent.NewClients(map[string]agent.RunnerClient{"claude": client}),
		&spyStore{accounts: map[string]*domain.AgentAccount{"a1": newClaudeAccount()}},
		&fakeCreds{blob: []byte("sk-ant-oat01-token")},
		zerolog.Nop(),
	).(*materializerAdapter)

	auth, err := m.UpstreamAuth(context.Background(), "a1")
	if err != nil {
		t.Fatalf("UpstreamAuth: %v", err)
	}
	if auth.Profile() != nil || auth.OAuthToken() != "oauth-token" {
		t.Fatalf("UpstreamAuth = %v, want the OAuth bearer", auth)
	}
}

func TestProbeUsageSnapshot_profileAccountIsUnsupportedWithoutAnyCall(t *testing.T) {
	m, client := newProfileMaterializer(t)

	snap, err := m.ProbeUsageSnapshot(context.Background(), "a1")
	if err != nil {
		t.Fatalf("ProbeUsageSnapshot: %v", err)
	}
	if snap.Status != "RATE_LIMIT_PLAN_STATUS_UNSUPPORTED" {
		t.Fatalf("status = %q, want unsupported", snap.Status)
	}
	if client.matCalls != 0 || client.probeCalls != 0 {
		t.Fatalf("plugin calls = materialize %d, probe %d; want none", client.matCalls, client.probeCalls)
	}
}

type vendorResponse struct {
	status int
	body   string
}

func (v vendorResponse) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: v.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(v.body))}, nil
}

func probeZai(t *testing.T, vendor vendorResponse) (domain.UsageSnapshot, error) {
	t.Helper()
	m, client := newMaterializerForProfile(t, "zai", agentcred.UpstreamProfileInput{
		Name: "zai", BaseURL: "https://api.z.ai/api/anthropic", AuthScheme: agentcred.AuthSchemeBearer,
		APIKey: profileKey, Models: agentcred.ModelMap{Default: "glm-5.4"},
	})
	m.quota.Transport = vendor
	snap, err := m.ProbeUsageSnapshot(context.Background(), "a1")
	if client.matCalls != 0 || client.probeCalls != 0 {
		t.Fatalf("plugin calls = materialize %d, probe %d; want none", client.matCalls, client.probeCalls)
	}
	return snap, err
}

func TestProbeUsageSnapshot_zaiAccountReportsItsPlanWindows(t *testing.T) {
	for _, tc := range []struct {
		weekly      int
		wantLimited bool
	}{{9, false}, {100, true}} {
		snap, err := probeZai(t, vendorResponse{200, fmt.Sprintf(`{"code":200,"data":{"level":"lite","limits":[
			{"type":"CREDIT_LIMIT","unit":3,"number":5,"percentage":27,"nextResetTime":1793604411468},
			{"type":"CREDIT_LIMIT","unit":6,"number":1,"percentage":%d,"nextResetTime":1793725974982}]}}`, tc.weekly)})
		if err != nil {
			t.Fatalf("ProbeUsageSnapshot: %v", err)
		}
		if snap.Util5h != 0.27 || snap.Util7d != float64(tc.weekly)/100 || snap.FetchedAt == nil || rotation.UsageSnapshotProbeUnavailable(snap) {
			t.Fatalf("snapshot = %+v, want a usable 27%% / %d%% reading", snap, tc.weekly)
		}
		if got := rotation.UsageSnapshotConfirmsLimited(snap); got != tc.wantLimited {
			t.Fatalf("weekly %d%%: limited = %t, want %t", tc.weekly, got, tc.wantLimited)
		}
	}
}

// Z.ai answers a refused key with HTTP 200 and no data. The key may still serve
// requests, so the account must not read as unused, limited or auth-failed.
func TestProbeUsageSnapshot_zaiKeyWithoutAPlanIsUnsupported(t *testing.T) {
	snap, err := probeZai(t, vendorResponse{200, `{"code":401,"msg":"token expired or incorrect","success":false}`})
	if err != nil {
		t.Fatalf("ProbeUsageSnapshot: %v", err)
	}
	if !rotation.UsageSnapshotProbeUnavailable(snap) {
		t.Fatalf("status = %q, want unsupported", snap.Status)
	}
}

func TestProbeUsageSnapshot_zaiThrottleBacksThePollerOff(t *testing.T) {
	_, err := probeZai(t, vendorResponse{429, ``})
	if !IsProbeThrottled(err) {
		t.Fatalf("err = %v, want a probe throttle", err)
	}
}

func TestClassifyVerification_profileAccountStaysEligible(t *testing.T) {
	err := fmt.Errorf("materialize claude account: %w", fmt.Errorf("materialize claude account %q: %w", "a1", credmaterialize.ErrUpstreamProfile))

	outcome, _ := classifyVerification(err, SmokeResult{}, time.Now())

	if outcome != domain.AuthCheckOutcomeUnavailable {
		t.Fatalf("outcome = %q, want unavailable (never auth-invalid)", outcome)
	}
}

// A profile blob on a row outside its pool (for example one installed by an
// older peer as an Anthropic account) is refused rather than served, since
// selection would treat it as the row's pool.
func TestMaterializeProfileAccount_refusesABlobOutsideItsRowsPool_Accounts_AC301502(t *testing.T) {
	for _, pool := range []string{"", "kimi"} {
		m, client := newProfileMaterializerInPool(t, pool)
		env, err := m.MaterializeAgentAccount(context.Background(), "a1")
		if err == nil || env != nil {
			t.Fatalf("pool %q: env %v, err %v; want a refusal", pool, env, err)
		}
		if client.matCalls != 0 {
			t.Fatalf("pool %q: plugin called %d times, want 0", pool, client.matCalls)
		}
		if strings.Contains(err.Error(), profileKey) {
			t.Fatalf("pool %q: error leaks the key", pool)
		}
	}
}
