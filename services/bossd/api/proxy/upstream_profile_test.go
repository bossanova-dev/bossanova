package proxy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/agentcred"
	"github.com/recurser/bossd/internal/domain"
)

// CurrentUpstream answers currentUpstream when set, else currentBearer as an
// Anthropic OAuth bearer.
func (f *fakeFailover) CurrentUpstream(_ context.Context, sessionID string) (domain.UpstreamAuth, error) {
	f.currentBearerCall++
	f.currentBearerID = sessionID
	if !f.currentUpstream.IsZero() {
		return f.currentUpstream, f.currentBearerErr
	}
	return domain.OAuthUpstream(f.currentBearer), f.currentBearerErr
}

// vendorRequest is what the third-party endpoint saw.
type vendorRequest struct {
	path   string
	auth   string
	apiKey string
	model  string
}

// vendorStub stands in for an Anthropic-compatible third-party endpoint served
// under /anthropic over TLS. Keys in limited answer 429; every other key 200.
type vendorStub struct {
	mu       sync.Mutex
	requests []vendorRequest
	limited  map[string]bool
	srv      *httptest.Server
}

func newVendorStub(t *testing.T, limited ...string) *vendorStub {
	t.Helper()
	v := &vendorStub{limited: map[string]bool{}}
	for _, k := range limited {
		v.limited[k] = true
	}
	v.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var parsed struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(body, &parsed)
		key := r.Header.Get("x-api-key")
		if bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
			key = bearer
		}
		v.mu.Lock()
		v.requests = append(v.requests, vendorRequest{
			path: r.URL.Path, auth: r.Header.Get("Authorization"), apiKey: r.Header.Get("x-api-key"), model: parsed.Model,
		})
		v.mu.Unlock()
		if v.limited[key] {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"rate_limit_error"}}`)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "vendor-ok")
	}))
	t.Cleanup(v.srv.Close)
	return v
}

func (v *vendorStub) all() []vendorRequest {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]vendorRequest(nil), v.requests...)
}

func (v *vendorStub) profile(t *testing.T, scheme agentcred.AuthScheme, key string) *agentcred.UpstreamProfile {
	t.Helper()
	p, err := agentcred.NewUpstreamProfile(agentcred.UpstreamProfileInput{
		Name: "deepseek", BaseURL: v.srv.URL + "/anthropic", AuthScheme: scheme, APIKey: key,
		Models: agentcred.ModelMap{Default: "deepseek-chat", Opus: "deepseek-reasoner"},
	})
	if err != nil {
		t.Fatalf("NewUpstreamProfile: %v", err)
	}
	return p
}

// startProfileProxy starts the real proxy with Anthropic pointed at anthropic
// and a transport that trusts the vendor's test certificate.
func startProfileProxy(t *testing.T, f Failover, anthropic *httptest.Server, vendor *vendorStub) (*ProxyServer, string) {
	t.Helper()
	ps, err := NewProxyServer(ProxyServerConfig{
		Failover: f, Logger: zerolog.Nop(), Upstream: anthropic.URL, Transport: vendor.srv.Client().Transport,
	})
	if err != nil {
		t.Fatalf("NewProxyServer: %v", err)
	}
	if err := ps.Listen(); err != nil {
		t.Fatalf("Listen: %v", err)
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- ps.Serve() }()
	t.Cleanup(func() {
		_, _ = ps.Shutdown(t.Context())
		<-serveErr
	})
	return ps, "http://127.0.0.1:" + strconv.Itoa(ps.Port())
}

// sendSentinel posts a Messages request the way a proxied Claude child does,
// carrying only the managed sentinel key.
func sendSentinel(t *testing.T, base, token, model string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/s/"+token+"/v1/messages",
		strings.NewReader(`{"model":"`+model+`","max_tokens":5,"messages":[]}`))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("x-api-key", domain.SentinelAPIKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func TestProxy_profileRequestReachesOnlyTheVendorInItsScheme_Accounts_AC301501(t *testing.T) {
	cases := []struct {
		scheme     agentcred.AuthScheme
		wantAuth   string
		wantAPIKey string
	}{
		{agentcred.AuthSchemeBearer, "Bearer vendor-key", ""},
		{agentcred.AuthSchemeXAPIKey, "", "vendor-key"},
	}
	for _, tc := range cases {
		t.Run(string(tc.scheme), func(t *testing.T) {
			anthropic, anthropicSrv := newFakeUpstream(t)
			vendor := newVendorStub(t)
			f := &fakeFailover{currentUpstream: domain.ProfileUpstream(vendor.profile(t, tc.scheme, "vendor-key"))}
			ps, base := startProfileProxy(t, f, anthropicSrv, vendor)

			status, body := sendSentinel(t, base, ps.TokenForSession("sess-1"), "claude-opus-4-1")

			if status != http.StatusOK || body != "vendor-ok" {
				t.Fatalf("response = %d %q, want 200 vendor-ok", status, body)
			}
			got := vendor.all()
			want := []vendorRequest{{path: "/anthropic/v1/messages", auth: tc.wantAuth, apiKey: tc.wantAPIKey, model: "deepseek-reasoner"}}
			if len(got) != 1 || got[0] != want[0] {
				t.Fatalf("vendor saw %+v, want %+v", got, want)
			}
			if n := len(anthropic.all()); n != 0 {
				t.Fatalf("Anthropic saw %d requests for a profile-bound session, want 0", n)
			}
		})
	}
}

func TestProxy_profile429RotatesToAnotherKeyInTheSamePool_Accounts_AC301502(t *testing.T) {
	anthropic, anthropicSrv := newFakeUpstream(t)
	vendor := newVendorStub(t, "key-one")
	f := &fakeFailover{
		currentUpstream: domain.ProfileUpstream(vendor.profile(t, agentcred.AuthSchemeBearer, "key-one")),
		result: domain.FailoverResult{
			Rotate: true, Auth: domain.ProfileUpstream(vendor.profile(t, agentcred.AuthSchemeBearer, "key-two")),
			FromAccountID: "ds-1", NextAccountID: "ds-2",
		},
	}
	ps, base := startProfileProxy(t, f, anthropicSrv, vendor)

	status, body := sendSentinel(t, base, ps.TokenForSession("sess-1"), "claude-sonnet-4-5")

	if status != http.StatusOK || body != "vendor-ok" {
		t.Fatalf("response = %d %q, want the replay's 200 vendor-ok", status, body)
	}
	got := vendor.all()
	want := []vendorRequest{
		{path: "/anthropic/v1/messages", auth: "Bearer key-one", model: "deepseek-chat"},
		{path: "/anthropic/v1/messages", auth: "Bearer key-two", model: "deepseek-chat"},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("vendor saw %+v, want %+v", got, want)
	}
	if f.commitCalls != 1 {
		t.Fatalf("CommitFailover calls = %d, want 1", f.commitCalls)
	}
	if n := len(anthropic.all()); n != 0 {
		t.Fatalf("Anthropic saw %d requests, want 0", n)
	}
}

func TestProxy_profile429WithNoPoolPeerReachesTheClient_Accounts_AC301502(t *testing.T) {
	anthropic, anthropicSrv := newFakeUpstream(t)
	vendor := newVendorStub(t, "key-one")
	f := &fakeFailover{currentUpstream: domain.ProfileUpstream(vendor.profile(t, agentcred.AuthSchemeBearer, "key-one"))}
	ps, base := startProfileProxy(t, f, anthropicSrv, vendor)

	status, _ := sendSentinel(t, base, ps.TokenForSession("sess-1"), "claude-sonnet-4-5")

	if status != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want the vendor's 429", status)
	}
	if n := len(vendor.all()); n != 1 {
		t.Fatalf("vendor saw %d requests, want 1", n)
	}
	if n := len(anthropic.all()); n != 0 {
		t.Fatalf("Anthropic saw %d requests, want 0", n)
	}
}
