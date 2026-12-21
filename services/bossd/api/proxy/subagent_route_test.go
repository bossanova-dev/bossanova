package proxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/recurser/bossalib/agentcred"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/rotation"
)

// poolFailover is a Failover with one binding per failover key: the plain
// target is the main binding, domain.ProxyTargetForSubagent(target) the
// subagent pool's. It records which key each call used, which is what proves a
// subagent-pool rotation never touches the main binding (and the reverse).
type poolFailover struct {
	*fakeFailover
	subagentModel string
	routeErr      error

	mu      sync.Mutex
	auth    map[string]domain.UpstreamAuth
	authErr map[string]error
	results map[string]domain.FailoverResult
	calls   []string
}

func newPoolFailover() *poolFailover {
	return &poolFailover{
		fakeFailover:  &fakeFailover{},
		subagentModel: poolModel,
		auth:          map[string]domain.UpstreamAuth{},
		authErr:       map[string]error{},
		results:       map[string]domain.FailoverResult{},
	}
}

func (f *poolFailover) record(call, key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call+":"+key)
}

func (f *poolFailover) called(call, key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == call+":"+key {
			n++
		}
	}
	return n
}

func (f *poolFailover) SubagentRoute(_ context.Context, target string, model func() string) (string, error) {
	if f.routeErr != nil {
		return "", f.routeErr
	}
	if f.subagentModel != "" && model() == f.subagentModel {
		return domain.ProxyTargetForSubagent(target), nil
	}
	return target, nil
}

func (f *poolFailover) CurrentUpstream(_ context.Context, key string) (domain.UpstreamAuth, error) {
	f.record("current", key)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.auth[key], f.authErr[key]
}

func (f *poolFailover) PrepareFailover(_ context.Context, key string, _ int) (domain.FailoverResult, error) {
	f.record("prepare", key)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.results[key], nil
}

func (f *poolFailover) PrepareFailoverKind(_ context.Context, key string, _ rotation.SignalKind, _ string) (domain.FailoverResult, error) {
	f.record("prepare", key)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.results[key], nil
}

func (f *poolFailover) CommitFailover(_ context.Context, key string, _ domain.FailoverResult) error {
	f.record("commit", key)
	return nil
}

const poolModel = "deepseek-chat" // the vendor profile's default model id

// subKey is the failover key a subagent-routed request for session "sess-1" uses.
var subKey = domain.ProxyTargetForSubagent("sess-1")

// TestProxy_subagentModelRoutesToThePool_Accounts_AC301507: an Anthropic main
// session whose no-model subagents carry the pool's model id sends exactly
// those requests to the vendor; the main model, an explicit tier and any other
// model stay on the main Anthropic binding.
func TestProxy_subagentModelRoutesToThePool_Accounts_AC301507(t *testing.T) {
	anthropic, anthropicSrv := newFakeUpstream(t)
	vendor := newVendorStub(t)
	f := newPoolFailover()
	f.auth["sess-1"] = domain.OAuthUpstream("second-token")
	f.auth[subKey] = domain.ProfileUpstream(vendor.profile(t, agentcred.AuthSchemeBearer, "vendor-key"))
	ps, base := startProfileProxy(t, f, anthropicSrv, vendor)
	token := ps.TokenForSession("sess-1")

	for _, model := range []string{"claude-opus-4-1", "claude-sonnet-4-5", "claude-haiku-4-5", "some-unknown-model"} {
		if status, body := sendSentinel(t, base, token, model); status != http.StatusOK || body != "pong" {
			t.Fatalf("%s: response = %d %q, want Anthropic's 200 pong", model, status, body)
		}
	}
	if n := len(vendor.all()); n != 0 {
		t.Fatalf("vendor saw %d requests for non-subagent models, want 0", n)
	}

	if status, body := sendSentinel(t, base, token, poolModel); status != http.StatusOK || body != "vendor-ok" {
		t.Fatalf("subagent: response = %d %q, want the vendor's 200", status, body)
	}
	got := vendor.all()
	if len(got) != 1 || got[0].auth != "Bearer vendor-key" || got[0].model != poolModel {
		t.Fatalf("vendor saw %+v, want one request with the pool key and model", got)
	}
	if n := len(anthropic.all()); n != 4 {
		t.Fatalf("Anthropic saw %d requests, want exactly the 4 main-agent ones", n)
	}
}

// TestProxy_subagent429RotatesOnlyWithinThePool_Accounts_AC301508: a vendor 429
// on a subagent request rotates, commits and sticks under the subagent key
// alone; the main binding is never prepared, committed or re-bound, and later
// main traffic still uses the main account.
func TestProxy_subagent429RotatesOnlyWithinThePool_Accounts_AC301508(t *testing.T) {
	anthropic, anthropicSrv := newFakeUpstream(t)
	vendor := newVendorStub(t, "key-one")
	f := newPoolFailover()
	f.auth["sess-1"] = domain.OAuthUpstream("second-token")
	f.auth[subKey] = domain.ProfileUpstream(vendor.profile(t, agentcred.AuthSchemeBearer, "key-one"))
	f.results[subKey] = domain.FailoverResult{
		Rotate: true, Auth: domain.ProfileUpstream(vendor.profile(t, agentcred.AuthSchemeBearer, "key-two")),
		FromAccountID: "ds-1", NextAccountID: "ds-2", Pool: "deepseek",
	}
	ps, base := startProfileProxy(t, f, anthropicSrv, vendor)
	token := ps.TokenForSession("sess-1")

	if status, body := sendSentinel(t, base, token, poolModel); status != http.StatusOK || body != "vendor-ok" {
		t.Fatalf("subagent: response = %d %q, want the replay's 200", status, body)
	}
	// The swap is sticky for the pool: the next subagent request goes straight to key-two.
	if status, _ := sendSentinel(t, base, token, poolModel); status != http.StatusOK {
		t.Fatalf("second subagent request status = %d", status)
	}
	var auths []string
	for _, r := range vendor.all() {
		auths = append(auths, r.auth)
	}
	if want := "Bearer key-one,Bearer key-two,Bearer key-two"; strings.Join(auths, ",") != want {
		t.Fatalf("vendor auth sequence = %v, want %s", auths, want)
	}
	// Main traffic is untouched by the pool's rotation.
	if status, body := sendSentinel(t, base, token, "claude-opus-4-1"); status != http.StatusOK || body != "pong" {
		t.Fatalf("main: response = %d %q", status, body)
	}
	if got := anthropic.all(); len(got) != 1 || got[0].auth != "Bearer second-token" {
		t.Fatalf("Anthropic saw %+v, want one request on the main bearer", got)
	}
	sub := subKey
	if f.called("prepare", sub) != 1 || f.called("commit", sub) != 1 {
		t.Fatalf("subagent key calls = %v, want one prepare and one commit", f.calls)
	}
	if f.called("prepare", "sess-1") != 0 || f.called("commit", "sess-1") != 0 {
		t.Fatalf("main key must see no failover call, got %v", f.calls)
	}
}

// TestProxy_mainRotationLeavesTheSubagentPoolAlone_Accounts_AC301508 is the
// reverse: a main-binding 429 commits under the plain key and the pool's sticky
// bearer survives.
func TestProxy_mainRotationLeavesTheSubagentPoolAlone_Accounts_AC301508(t *testing.T) {
	anthropic, anthropicSrv := newFakeUpstream(t)
	vendor := newVendorStub(t)
	f := newPoolFailover()
	f.auth["sess-1"] = domain.OAuthUpstream("first-token") // limited at Anthropic
	f.auth[subKey] = domain.ProfileUpstream(vendor.profile(t, agentcred.AuthSchemeBearer, "vendor-key"))
	f.results["sess-1"] = domain.FailoverResult{
		Rotate: true, Auth: domain.OAuthUpstream("second-token"), FromAccountID: "a-1", NextAccountID: "a-2",
	}
	ps, base := startProfileProxy(t, f, anthropicSrv, vendor)
	token := ps.TokenForSession("sess-1")

	if status, body := sendSentinel(t, base, token, "claude-opus-4-1"); status != http.StatusOK || body != "pong" {
		t.Fatalf("main: response = %d %q, want the replay's 200", status, body)
	}
	if status, _ := sendSentinel(t, base, token, poolModel); status != http.StatusOK {
		t.Fatalf("subagent status = %d", status)
	}
	if f.called("prepare", subKey) != 0 || f.called("commit", subKey) != 0 {
		t.Fatalf("subagent key must see no failover call, got %v", f.calls)
	}
	if f.called("commit", "sess-1") != 1 {
		t.Fatalf("main commit calls = %v", f.calls)
	}
	if got := vendor.all(); len(got) != 1 || got[0].auth != "Bearer vendor-key" {
		t.Fatalf("vendor saw %+v", got)
	}
	if n := len(anthropic.all()); n != 2 {
		t.Fatalf("Anthropic saw %d requests, want the main leg plus its replay", n)
	}
}

// TestProxy_subagentWithNoKeyLeftGetsTheVendor429_Accounts_AC301509: when the
// pool has no other key the subagent request surfaces the 429 and nothing is
// ever sent to Anthropic, whatever the main account could serve.
func TestProxy_subagentWithNoKeyLeftGetsTheVendor429_Accounts_AC301509(t *testing.T) {
	anthropic, anthropicSrv := newFakeUpstream(t)
	vendor := newVendorStub(t, "key-one")
	f := newPoolFailover()
	f.auth["sess-1"] = domain.OAuthUpstream("second-token")
	f.auth[subKey] = domain.ProfileUpstream(vendor.profile(t, agentcred.AuthSchemeBearer, "key-one"))
	ps, base := startProfileProxy(t, f, anthropicSrv, vendor)

	status, _ := sendSentinel(t, base, ps.TokenForSession("sess-1"), poolModel)

	if status != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want the vendor's 429", status)
	}
	if n := len(anthropic.all()); n != 0 {
		t.Fatalf("Anthropic saw %d requests for an exhausted subagent pool, want 0", n)
	}
	if f.called("commit", subKey) != 0 || f.called("commit", "sess-1") != 0 {
		t.Fatalf("nothing may be committed, got %v", f.calls)
	}
}

// TestProxy_subagentPoolAccountGoneFailsClosed_Accounts_AC301509: a removed
// subagent account answers a local 401, an unresolved one a retryable 503, and
// neither forwards a byte to the vendor or to Anthropic.
func TestProxy_subagentPoolAccountGoneFailsClosed_Accounts_AC301509(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
	}{
		{"removed", fmt.Errorf("subagent account removed: %w", domain.ErrUpstreamAuthAbsent), http.StatusUnauthorized},
		{"lookup_error", errors.New("keyring unavailable"), http.StatusServiceUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			anthropic, anthropicSrv := newFakeUpstream(t)
			vendor := newVendorStub(t)
			f := newPoolFailover()
			f.auth["sess-1"] = domain.OAuthUpstream("second-token")
			f.authErr[subKey] = tc.err
			ps, base := startProfileProxy(t, f, anthropicSrv, vendor)

			status, _ := sendSentinel(t, base, ps.TokenForSession("sess-1"), poolModel)

			if status != tc.wantStatus {
				t.Fatalf("status = %d, want %d", status, tc.wantStatus)
			}
			if len(vendor.all()) != 0 || len(anthropic.all()) != 0 {
				t.Fatalf("nothing may be forwarded: vendor %d, Anthropic %d", len(vendor.all()), len(anthropic.all()))
			}
		})
	}
}

// TestProxy_subagentRouteLookupFailureFailsClosed_Accounts_AC301509: when the
// binding cannot be read the request is refused, not guessed onto main.
func TestProxy_subagentRouteLookupFailureFailsClosed_Accounts_AC301509(t *testing.T) {
	anthropic, anthropicSrv := newFakeUpstream(t)
	vendor := newVendorStub(t)
	f := newPoolFailover()
	f.auth["sess-1"] = domain.OAuthUpstream("second-token")
	f.routeErr = errors.New("database is locked")
	ps, base := startProfileProxy(t, f, anthropicSrv, vendor)

	status, _ := sendSentinel(t, base, ps.TokenForSession("sess-1"), poolModel)

	if status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want a retryable 503", status)
	}
	if len(vendor.all()) != 0 || len(anthropic.all()) != 0 {
		t.Fatalf("nothing may be forwarded on a lookup failure")
	}
}

// TestProxy_oversizedBodyIsServedByTheMainBinding_Accounts_AC301510 documents
// the cap: a body over maxBufferedBody is never read, so even one carrying the
// pool's model id is served by the main binding.
func TestProxy_oversizedBodyIsServedByTheMainBinding_Accounts_AC301510(t *testing.T) {
	anthropic, anthropicSrv := newFakeUpstream(t)
	vendor := newVendorStub(t)
	f := newPoolFailover()
	f.auth["sess-1"] = domain.OAuthUpstream("second-token")
	f.auth[subKey] = domain.ProfileUpstream(vendor.profile(t, agentcred.AuthSchemeBearer, "vendor-key"))
	ps, base := startProfileProxy(t, f, anthropicSrv, vendor)

	pad := strings.Repeat("x", maxBufferedBody+1024)
	req, err := http.NewRequest(http.MethodPost, base+"/s/"+ps.TokenForSession("sess-1")+"/v1/messages",
		strings.NewReader(`{"model":"`+poolModel+`","pad":"`+pad+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("x-api-key", domain.SentinelAPIKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if len(vendor.all()) != 0 || len(anthropic.all()) != 1 {
		t.Fatalf("oversized body: vendor %d, Anthropic %d; want 0 and 1", len(vendor.all()), len(anthropic.all()))
	}
}
