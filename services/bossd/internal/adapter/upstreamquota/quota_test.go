package upstreamquota

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/recurser/bossalib/agentcred"
	"github.com/recurser/bossd/internal/domain"
)

const testKey = "sk-vendor-quota-key"

// vendor answers every request with one response and records what it was asked.
type vendor struct {
	status   int
	location string
	body     string
	requests []*http.Request
}

func (v *vendor) RoundTrip(r *http.Request) (*http.Response, error) {
	v.requests = append(v.requests, r)
	h := http.Header{}
	if v.location != "" {
		h.Set("Location", v.location)
	}
	return &http.Response{StatusCode: v.status, Header: h, Body: io.NopCloser(strings.NewReader(v.body)), Request: r}, nil
}

func read(t *testing.T, baseURL string, v *vendor) (domain.UsageSnapshot, bool, error) {
	t.Helper()
	p, err := agentcred.NewUpstreamProfile(agentcred.UpstreamProfileInput{
		Name: "vendor", BaseURL: baseURL, AuthScheme: agentcred.AuthSchemeBearer, APIKey: testKey,
		Models: agentcred.ModelMap{Default: "vendor-flash"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return Reader{Transport: v}.Read(context.Background(), p)
}

const zai = "https://api.z.ai/api/anthropic"

func TestReadMapsEachPlanGenerationsWindows(t *testing.T) {
	const reset5h, reset7d = 1793604411468, 1793725974982
	for name, body := range map[string]string{
		"credit plan": `{"code":200,"success":true,"data":{"level":"lite","limits":[
			{"type":"CREDIT_LIMIT","unit":3,"number":5,"usage":2000,"currentValue":556,"remaining":1443,"percentage":27,"nextResetTime":1793604411468},
			{"type":"CREDIT_LIMIT","unit":6,"number":1,"usage":10000,"currentValue":901,"remaining":9098,"percentage":9,"nextResetTime":1793725974982}]}}`,
		"older plan with a tool-call window": `{"code":200,"data":{"level":"lite","limits":[
			{"type":"TIME_LIMIT","unit":5,"number":1,"percentage":80,"nextResetTime":1795000000000},
			{"type":"TOKENS_LIMIT","unit":6,"number":7,"percentage":9,"nextResetTime":1793725974982},
			{"type":"TOKENS_LIMIT","unit":3,"number":5,"percentage":27,"nextResetTime":1793604411468}]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			v := &vendor{status: 200, body: body}
			snap, ok, err := read(t, zai, v)
			if err != nil || !ok {
				t.Fatalf("Read = ok %t, err %v; want a quota", ok, err)
			}
			if snap.Util5h != 0.27 || snap.Util7d != 0.09 || snap.PlanTier != "lite" {
				t.Fatalf("snapshot = %+v, want 27%% / 9%% on lite", snap)
			}
			if snap.Reset5h == nil || !snap.Reset5h.Equal(time.UnixMilli(reset5h)) || snap.Reset7d == nil || !snap.Reset7d.Equal(time.UnixMilli(reset7d)) {
				t.Fatalf("resets = %v / %v", snap.Reset5h, snap.Reset7d)
			}
			r := v.requests[0]
			if r.Method != http.MethodGet || r.URL.String() != "https://api.z.ai/api/monitor/usage/quota/limit" || r.Header.Get("Authorization") != "Bearer "+testKey {
				t.Fatalf("request = %s %s", r.Method, r.URL)
			}
		})
	}
}

func TestReadReportsNoQuotaRatherThanZeroUse(t *testing.T) {
	for name, body := range map[string]string{
		"refused key":     `{"code":401,"msg":"token expired or incorrect","success":false}`,
		"no plan":         `{"code":500,"success":false,"data":null}`,
		"unknown windows": `{"code":200,"data":{"limits":[{"type":"CREDIT_LIMIT","unit":9,"number":1,"percentage":4},{"type":"CREDIT_LIMIT","unit":3,"number":5}]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			if snap, ok, err := read(t, zai, &vendor{status: 200, body: body}); ok || err != nil {
				t.Fatalf("Read = %+v, ok %t, err %v; want no quota and no error", snap, ok, err)
			}
		})
	}
}

func TestReadSendsNothingToAVendorWithoutAQuotaEndpoint(t *testing.T) {
	for _, base := range []string{"https://api.deepseek.com/anthropic", "https://api.z.ai.example.com/api/anthropic"} {
		v := &vendor{status: 200}
		if _, ok, err := read(t, base, v); ok || err != nil || len(v.requests) != 0 {
			t.Fatalf("%s: ok %t, err %v, %d requests; want none", base, ok, err, len(v.requests))
		}
	}
}

func TestReadFailuresKeepTheKeyOnTheVendorAndOutOfTheError(t *testing.T) {
	for name, v := range map[string]*vendor{
		"redirect":     {status: 302, location: "https://elsewhere.example/collect"},
		"server error": {status: 500, body: testKey},
		"not JSON":     {status: 200, body: "<html>" + testKey},
	} {
		t.Run(name, func(t *testing.T) {
			_, ok, err := read(t, zai, v)
			if err == nil || ok || strings.Contains(err.Error(), testKey) {
				t.Fatalf("Read = ok %t, err %v; want an error without the key", ok, err)
			}
			if len(v.requests) != 1 {
				t.Fatalf("%d requests, want the redirect left unfollowed", len(v.requests))
			}
		})
	}
	_, _, err := read(t, zai, &vendor{status: 429})
	if throttled := (*ThrottledError)(nil); !errors.As(err, &throttled) {
		t.Fatalf("429 err = %v, want ThrottledError", err)
	}
}
