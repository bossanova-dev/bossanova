// Package wstunnel carries the daemon's HTTP/2 connection inside one
// WebSocket, for a front proxy that passes WebSocket upgrades but not
// full-duplex HTTP/2, which DaemonStream and TerminalStream need. bossd dials
// and bosso accepts. What the two say over the connection does not change.
package wstunnel

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/net/http2"
)

const (
	// Path is where bosso accepts the upgrade.
	Path = "/ws/daemon"
	// maxMessageBytes bounds one WebSocket message. An HTTP/2 write is one
	// frame and its header, far below this.
	maxMessageBytes = 1 << 20
	// handshakeTimeout bounds the dial and upgrade, so an orchestrator that
	// never answers cannot hold a reconnect for minutes.
	handshakeTimeout = 30 * time.Second
)

// NewTransport returns an HTTP/2 transport whose connections are WebSockets to
// Path under baseURL, an http or https URL. Every request goes to baseURL,
// whatever host it names. upgrade dials the WebSocket, so its proxy and TLS
// settings apply.
func NewTransport(baseURL string, upgrade *http.Client) *http2.Transport {
	endpoint := strings.TrimSuffix(baseURL, "/") + Path
	return &http2.Transport{
		AllowHTTP: true,
		DialTLSContext: func(ctx context.Context, _, _ string, _ *tls.Config) (net.Conn, error) {
			ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
			defer cancel()
			ws, _, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{HTTPClient: upgrade}) //nolint:bodyclose // websocket.Dial closes the response body itself
			if err != nil {
				return nil, fmt.Errorf("dial daemon tunnel: %w", err)
			}
			return Conn(ws), nil
		},
	}
}

// Conn presents a WebSocket as the byte stream HTTP/2 runs on.
func Conn(ws *websocket.Conn) net.Conn {
	// The connection outlives the dial or upgrade request that made it.
	stream := websocket.NetConn(context.Background(), ws, websocket.MessageBinary)
	// NetConn lifts the read limit, so this must come after it.
	ws.SetReadLimit(maxMessageBytes)
	return conn{Conn: stream, ws: ws}
}

type conn struct {
	net.Conn
	ws *websocket.Conn
}

// Close drops the socket without the WebSocket close handshake. HTTP/2 says
// goodbye itself, and the handshake waits seconds on a peer that has gone.
func (c conn) Close() error {
	err := c.ws.CloseNow()
	_ = c.Conn.Close()
	return err
}
