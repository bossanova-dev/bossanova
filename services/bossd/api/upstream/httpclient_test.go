package upstream

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/http2"
)

// TestUpgradeTransportPreservesProxy verifies the WebSocket dial keeps
// net/http's environment proxy behavior. Corporate and controlled production
// environments may depend on HTTPS_PROXY/NO_PROXY.
func TestUpgradeTransportPreservesProxy(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://proxy.example:3128")
	t.Setenv("NO_PROXY", "")

	tr := newUpgradeTransport()
	if tr.Proxy == nil {
		t.Fatal("expected ProxyFromEnvironment-compatible proxy function")
	}
	req, err := http.NewRequest(http.MethodGet, "https://orchestrator.bossanova.dev/ws/daemon", nil)
	if err != nil {
		t.Fatal(err)
	}
	proxyURL, err := tr.Proxy(req)
	if err != nil {
		t.Fatalf("Proxy returned error: %v", err)
	}
	if proxyURL == nil || proxyURL.String() != "http://proxy.example:3128" {
		t.Fatalf("proxy URL = %v, want http://proxy.example:3128", proxyURL)
	}
}

// A redirect followed on the upgrade would move the tunnel, and every bearer
// token sent through it, to another origin.
func TestBuildUpstreamHTTPClient_RefusesRedirect(t *testing.T) {
	var elsewhereRequests atomic.Int32
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		elsewhereRequests.Add(1)
	}))
	t.Cleanup(elsewhere.Close)
	orchestrator := httptest.NewServer(http.RedirectHandler(elsewhere.URL, http.StatusFound))
	t.Cleanup(orchestrator.Close)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, orchestrator.URL+"/call", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := BuildUpstreamHTTPClient(orchestrator.URL).Do(req)
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("request through a redirected upgrade succeeded, want a dial error")
	}
	if got := elsewhereRequests.Load(); got != 0 {
		t.Errorf("redirect target received %d requests, want 0", got)
	}
}

// TestBuildUpstreamHTTPClient_Keepalive pins what detects a half-open tunnel
// and keeps an idle one from being dropped, and the absence of a wall-clock
// timeout on the long-lived streams.
func TestBuildUpstreamHTTPClient_Keepalive(t *testing.T) {
	c := BuildUpstreamHTTPClient("https://orchestrator.bossanova.dev")
	wrapped, ok := c.Transport.(*RedialTransport)
	if !ok {
		t.Fatalf("transport = %T, want *RedialTransport", c.Transport)
	}
	tr, ok := wrapped.Current().(*http2.Transport)
	if !ok {
		t.Fatalf("inner transport = %T, want *http2.Transport", wrapped.Current())
	}
	if tr.ReadIdleTimeout != HTTP2ReadIdleTimeout {
		t.Errorf("ReadIdleTimeout = %s, want %s", tr.ReadIdleTimeout, HTTP2ReadIdleTimeout)
	}
	if tr.PingTimeout != HTTP2PingTimeout {
		t.Errorf("PingTimeout = %s, want %s", tr.PingTimeout, HTTP2PingTimeout)
	}
	if c.Timeout != 0 {
		t.Errorf("Timeout = %s, want 0 (long-lived bidi streams must not have a client wall-clock timeout)", c.Timeout)
	}
}

// TestWorkOSRefreshHTTPClientHasHalfOpenDetection guards the client used for
// the refresh exchange — the one whose failure signs the machine out once its
// replay budget is spent (BOS-941). It previously used
// http.DefaultTransport, which has no HTTP/2 keepalive: a pooled connection to
// api.workos.com that had gone half-open (laptop sleep, Wi-Fi or VPN path
// change) was handed straight back out, the request was written into a dead
// connection, and the resulting timeout was classified as a dispatched
// exchange with an unknown outcome — the state that forces a manual re-login.
func TestWorkOSRefreshHTTPClientHasHalfOpenDetection(t *testing.T) {
	c := newWorkOSRefreshHTTPClient()

	tr, ok := c.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("refresh client transport = %T, want *http.Transport", c.Transport)
	}
	if tr == http.DefaultTransport {
		t.Fatal("refresh client uses http.DefaultTransport, which has no HTTP/2 keepalive")
	}
	// ConfigureTransports registers the h2 upgrade under "h2"; its absence
	// means the keepalive knobs were never wired in.
	if _, registered := tr.TLSNextProto["h2"]; !registered {
		t.Fatal("refresh client transport has no HTTP/2 upgrade registered")
	}
	if c.Timeout != workOSRefreshTimeout {
		t.Errorf("Timeout = %s, want %s", c.Timeout, workOSRefreshTimeout)
	}
	// This assertion used to be a FLOOR (">10s"), on the theory that an
	// overrun was unrecoverable so the budget had to cover a cold DNS lookup,
	// TCP connect, TLS handshake and round trip on a just-woken machine.
	// BOS-941 inverted it: WorkOS's replay grace window makes an overrun
	// recoverable, and makes a long timeout the thing that breaks recovery,
	// because a replay issued after the window closed lands on an answer
	// instead of on the documented idempotent repeat. The full budget
	// arithmetic is pinned by TestWorkOSReplayBudgetFitsGraceWindow; the
	// property that belongs here is the single exchange's own: it must not be
	// able to spend the whole window by itself.
	if workOSRefreshTimeout >= workOSReplayGraceWindow {
		t.Errorf("workOSRefreshTimeout = %s, want less than the %s WorkOS replay grace window",
			workOSRefreshTimeout, workOSReplayGraceWindow)
	}
	// Inverting the old assertion removed the only FLOOR in the package, and
	// the ceiling above cannot supply one: workOSRefreshTimeout = 100ms would
	// satisfy every other test here while timing out on healthy exchanges and
	// spending the whole replay budget before a cold DNS lookup finished. The
	// cold-wake reasoning that justified raising the budget from 10s did not
	// become wrong when BOS-941 capped it — it stopped being the ONLY
	// consideration. So keep a floor, well under the 8s the budget is sized
	// for, that still fails loudly if someone shrinks the exchange to
	// something no real network round trip can complete in.
	if workOSRefreshTimeout < 5*time.Second {
		t.Errorf("workOSRefreshTimeout = %s, want at least 5s so a cold DNS lookup, TCP connect, TLS handshake and round trip can finish",
			workOSRefreshTimeout)
	}
}
