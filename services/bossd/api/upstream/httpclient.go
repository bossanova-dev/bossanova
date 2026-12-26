package upstream

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/http2"

	"github.com/recurser/bossalib/wstunnel"
)

// HTTP/2 client keepalive values. These mirror the server-side keepalive in
// bosso (services/bosso/internal/server/keepalive.go): after 20s of inbound
// idleness the client sends a PING and waits up to 10s for the PONG, so a
// dead peer is detected in ~30s.
//
// Why the daemon needs its OWN keepalive: the DaemonStream and TerminalStream
// are long-lived bidi streams whose reader blocks in stream.Receive(). If the
// underlying TCP connection goes half-open — no FIN/RST, which is exactly what
// happens on laptop sleep/wake or a Wi-Fi/network-path change — Receive()
// blocks forever with no client-level read deadline. The stream's reconnect
// loop never runs, the daemon never re-registers, and it silently disappears
// from the web ("daemon not available" / "No repositories available") even
// though the process is otherwise healthy. bosso's server keepalive detects
// the dead stream and drops the daemon, but only client keepalive gets the
// daemon to notice and reconnect.
const (
	HTTP2ReadIdleTimeout = 20 * time.Second
	HTTP2PingTimeout     = 10 * time.Second
)

// Match net/http's default idle lifetime so retired pools drain once requests
// that were active during Redial finish.
const idleConnTimeout = 90 * time.Second

// BuildUpstreamHTTPClient constructs the *http.Client the daemon uses to talk
// to the orchestrator. It speaks HTTP/2 (ConnectRPC bidi streams require it)
// inside a WebSocket, so the connection passes a proxy that cannot carry
// full-duplex HTTP/2, and it sends every request to orchestratorURL. HTTP/2
// keepalive PINGs detect half-open streams, and they are the traffic that stops
// a proxy from dropping the WebSocket as idle.
//
// No client-level Timeout is set: DaemonStream and TerminalStream are
// long-lived, and http.Client.Timeout is a hard wall on the whole request
// (including reading the response body), which would tear the stream every
// Timeout seconds. Unary callers (RegisterDaemon) bound themselves with
// context.WithTimeout instead. Half-open detection is handled by the HTTP/2
// keepalive above, not by a blunt client timeout.
func BuildUpstreamHTTPClient(orchestratorURL string) *http.Client {
	conns := &connSet{}
	transport := newRedialTransport(func() http.RoundTripper {
		tr := wstunnel.NewTransport(orchestratorURL, newUpgradeClient())
		tr.DialTLSContext = conns.track(tr.DialTLSContext)
		tr.IdleConnTimeout = idleConnTimeout //nolint:staticcheck // The tunnel pool needs its own idle lifetime until this transport migrates to net/http.
		tr.ReadIdleTimeout = HTTP2ReadIdleTimeout
		tr.PingTimeout = HTTP2PingTimeout
		return tr
	})
	transport.conns = conns
	return &http.Client{Transport: transport}
}

// newUpgradeClient dials the WebSocket. It follows no redirect: the tunnel
// carries every later bearer token, so it must stay on the configured origin.
func newUpgradeClient() *http.Client {
	return &http.Client{
		Transport:     newUpgradeTransport(),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// newUpgradeTransport is a copy of http.DefaultTransport, so HTTPS_PROXY and
// NO_PROXY apply to the WebSocket dial.
func newUpgradeTransport() *http.Transport {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		// http.DefaultTransport is always *http.Transport in std net/http; this
		// defensive fallback keeps the assertion checked for forcetypeassert.
		base = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	return base.Clone()
}

// RedialTransport replaces the connection pool for subsequent requests without
// interrupting requests still using the previous pool.
type RedialTransport struct {
	factory func() http.RoundTripper
	current atomic.Pointer[transportGeneration]
	// conns holds every pool's open connections. Nil when nothing tracks them.
	conns *connSet
}

type transportGeneration struct{ transport http.RoundTripper }

func newRedialTransport(factory func() http.RoundTripper) *RedialTransport {
	tr := &RedialTransport{factory: factory}
	tr.current.Store(&transportGeneration{transport: factory()})
	return tr
}

// Current returns the transport used by new requests.
func (t *RedialTransport) Current() http.RoundTripper { return t.current.Load().transport }

// RoundTrip sends a request through the current connection pool.
func (t *RedialTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return t.Current().RoundTrip(req)
}

// Redial forces subsequent requests to establish connections in a fresh pool.
func (t *RedialTransport) Redial() {
	old := t.current.Swap(&transportGeneration{transport: t.factory()})
	closeTransportIdleConnections(old.transport)
}

// CloseIdleConnections closes idle connections in the current pool.
func (t *RedialTransport) CloseIdleConnections() { closeTransportIdleConnections(t.Current()) }

// CloseConnections closes every connection of every pool, busy ones too.
func (t *RedialTransport) CloseConnections() {
	if t.conns != nil {
		t.conns.closeAll()
	}
}

func closeTransportConnections(tr http.RoundTripper) {
	if closer, ok := tr.(interface{ CloseConnections() }); ok {
		closer.CloseConnections()
	}
}

func closeTransportIdleConnections(tr http.RoundTripper) {
	if closer, ok := tr.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

// buildKeepaliveHTTPSTransport is http.DefaultTransport with the upstream
// connection's HTTP/2 keepalive.
func buildKeepaliveHTTPSTransport() (*http.Transport, *http2.Transport) {
	tr := newUpgradeTransport()
	h2tr, err := http2.ConfigureTransports(tr)
	if err != nil {
		// Clone of http.DefaultTransport has no custom TLSNextProto state, so
		// this is an internal invariant failure rather than user input.
		panic(err)
	}
	h2tr.ReadIdleTimeout = HTTP2ReadIdleTimeout
	h2tr.PingTimeout = HTTP2PingTimeout
	return tr, h2tr
}

// dialTLS is http2.Transport's DialTLSContext.
type dialTLS = func(ctx context.Context, network, addr string, cfg *tls.Config) (net.Conn, error)

// connSet is the open connections of one upstream client, so they can be
// closed while requests are still using them.
type connSet struct {
	mu    sync.Mutex
	conns map[*trackedConn]struct{}
	// closes counts closeAll, so a dial that straddles one is closed too.
	closes int
}

func (s *connSet) track(dial dialTLS) dialTLS {
	return func(ctx context.Context, network, addr string, cfg *tls.Config) (net.Conn, error) {
		s.mu.Lock()
		before := s.closes
		s.mu.Unlock()
		conn, err := dial(ctx, network, addr, cfg)
		if err != nil {
			return nil, err
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.closes != before {
			_ = conn.Close()
			return nil, net.ErrClosed
		}
		if s.conns == nil {
			s.conns = map[*trackedConn]struct{}{}
		}
		tracked := &trackedConn{Conn: conn, set: s}
		s.conns[tracked] = struct{}{}
		return tracked, nil
	}
}

func (s *connSet) closeAll() {
	s.mu.Lock()
	s.closes++
	open := s.conns
	s.conns = nil
	s.mu.Unlock()
	for conn := range open {
		_ = conn.Conn.Close()
	}
}

type trackedConn struct {
	net.Conn
	set *connSet
}

func (c *trackedConn) Close() error {
	c.set.mu.Lock()
	delete(c.set.conns, c)
	c.set.mu.Unlock()
	return c.Conn.Close()
}
