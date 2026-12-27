package proxy

import (
	"context"
	"errors"
	"fmt"
	"net"
)

// errFixedPortHeld means a live listener answered on the port.
var errFixedPortHeld = errors.New("port already held by a live listener")

// listenFixed releases the port lock before the caller's ephemeral fallback.
func (p *ProxyServer) listenFixed(lc *net.ListenConfig, port int) (net.Listener, error) {
	release, err := acquireFixedPortLock(port, fixedPortLockWait)
	if err != nil {
		p.logger.Warn().Err(err).Int("configured_port", port).
			Msg("failover proxy: fixed port lock unavailable; probing and binding without serialization")
	} else {
		defer release()
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	held := fixedPortHeldByLiveListener(addr, fixedPortProbeTimeout)
	if afterFixedPortProbe != nil {
		afterFixedPortProbe(addr)
	}
	if held {
		return nil, errFixedPortHeld
	}
	return lc.Listen(context.Background(), "tcp", addr)
}
