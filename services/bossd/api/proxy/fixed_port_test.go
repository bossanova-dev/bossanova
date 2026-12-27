package proxy

import (
	"context"
	"fmt"
	"net"
	"testing"

	"github.com/rs/zerolog"
)

// TestProxyListen_PrefersOpenPanesPort asserts a restart binds the port open
// chats are baked to over the configured one, and uses the configured one when
// that port has been taken since.
func TestProxyListen_PrefersOpenPanesPort(t *testing.T) {
	isolateFixedPortLocks(t)
	for _, taken := range []bool{false, true} {
		t.Run(fmt.Sprintf("taken=%v", taken), func(t *testing.T) {
			port, panes := freeLoopbackPort(t), freeLoopbackPort(t)
			for panes == port {
				panes = freeLoopbackPort(t)
			}
			want := panes
			if taken {
				want = port
				held, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", panes))
				if err != nil {
					t.Skipf("could not hold port %d: %v", panes, err)
				}
				defer func() { _ = held.Close() }()
			}
			ps, err := NewProxyServer(ProxyServerConfig{Logger: zerolog.Nop(), Port: port, OpenPanesPort: panes})
			if err != nil {
				t.Fatalf("NewProxyServer: %v", err)
			}
			if err := ps.Listen(); err != nil {
				t.Fatalf("Listen: %v", err)
			}
			defer func() { _, _ = ps.Shutdown(context.Background()) }()
			if ps.Port() != want || ps.FixedPortLost() {
				t.Fatalf("Port() = %d, lost = %v; want %d and not lost", ps.Port(), ps.FixedPortLost(), want)
			}
		})
	}
}
