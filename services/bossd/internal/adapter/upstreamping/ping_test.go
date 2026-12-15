package upstreamping

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/recurser/bossalib/agentcred"
	"github.com/recurser/bossd/internal/domain"
)

const testKey = "sk-vendor-ping-key"

func profileFor(t *testing.T, srv *httptest.Server, scheme agentcred.AuthScheme) *agentcred.UpstreamProfile {
	t.Helper()
	p, err := agentcred.NewUpstreamProfile(agentcred.UpstreamProfileInput{
		Name: "vendor", BaseURL: srv.URL + "/anthropic", AuthScheme: scheme, APIKey: testKey,
		Models: agentcred.ModelMap{Default: "vendor-flash"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPingSendsOneMinimalCallWithTheSchemeHeader(t *testing.T) {
	for _, tc := range []struct {
		scheme     agentcred.AuthScheme
		header     string
		wantHeader string
	}{
		{agentcred.AuthSchemeBearer, "Authorization", "Bearer " + testKey},
		{agentcred.AuthSchemeXAPIKey, "x-api-key", testKey},
	} {
		t.Run(string(tc.scheme), func(t *testing.T) {
			var calls int
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				var body struct {
					Model     string `json:"model"`
					MaxTokens int    `json:"max_tokens"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				if r.URL.Path != "/anthropic/v1/messages" || r.Header.Get(tc.header) != tc.wantHeader ||
					body.Model != "vendor-flash" || body.MaxTokens != 1 {
					t.Errorf("ping = %s %s=%q model=%q max_tokens=%d", r.URL.Path, tc.header, r.Header.Get(tc.header), body.Model, body.MaxTokens)
				}
				w.WriteHeader(http.StatusOK)
			}))
			defer srv.Close()
			if err := (Pinger{Client: srv.Client()}).Ping(context.Background(), profileFor(t, srv, tc.scheme)); err != nil {
				t.Fatalf("Ping() = %v, want nil", err)
			}
			if calls != 1 {
				t.Fatalf("endpoint saw %d calls, want 1", calls)
			}
		})
	}
}

func TestPingClassifiesRejectionWithoutLeakingTheKey(t *testing.T) {
	for status, wantRejected := range map[int]bool{
		http.StatusUnauthorized:        true,
		http.StatusForbidden:           true,
		http.StatusPaymentRequired:     false,
		http.StatusInternalServerError: false,
	} {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":"bad key ` + testKey + `"}`))
		}))
		err := (Pinger{Client: srv.Client()}).Ping(context.Background(), profileFor(t, srv, agentcred.AuthSchemeBearer))
		srv.Close()
		if err == nil || errors.Is(err, domain.ErrUpstreamKeyRejected) != wantRejected {
			t.Fatalf("status %d: Ping() = %v, want rejected=%v", status, err, wantRejected)
		}
		if strings.Contains(err.Error(), testKey) {
			t.Fatalf("status %d: error leaked the key: %v", status, err)
		}
	}
}

func TestPingNeverFollowsARedirectWithTheKey(t *testing.T) {
	var elsewhere int
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		elsewhere++
		w.WriteHeader(http.StatusOK)
	}))
	defer other.Close()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/v1/messages", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	client := *noRedirectClient
	client.Transport = srv.Client().Transport

	err := Pinger{Client: &client}.Ping(t.Context(), profileFor(t, srv, agentcred.AuthSchemeXAPIKey))

	if err == nil {
		t.Fatal("a redirect was reported as an accepted key")
	}
	if elsewhere != 0 {
		t.Fatalf("the redirect target received %d requests, want 0", elsewhere)
	}
}
