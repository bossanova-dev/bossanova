package proxy

import (
	"context"
	"net/http"

	"github.com/recurser/bossd/internal/domain"
)

// SubagentRouter picks the failover key a request is served under: target
// itself, or domain.ProxyTargetForSubagent(target) when the target has a
// subagent pool and model() (the request's top-level model, read lazily so an
// unbound target never has its body parsed) equals the pool's model id. Every
// later Failover call, and the sticky bearer cache, use the returned key, so a
// subagent-pool 429/401 rotates only inside that pool and never touches the
// main binding (or the reverse). A lookup error fails the request closed
// (local 401/503) rather than guessing a pool.
type SubagentRouter interface {
	SubagentRoute(ctx context.Context, target string, model func() string) (string, error)
}

// subagentRoute returns the failover key handleProxy uses for every step. A
// body over maxBufferedBody is never read, so its model is unknown and it is
// served by the main binding. sessionID stays the identity for logs, stream
// records and the path token. ok=false means the response is already written.
func (p *ProxyServer) subagentRoute(w http.ResponseWriter, r *http.Request, sessionID string, buffered []byte, canFailover bool) (routeID string, ok bool) {
	if !canFailover || hasClientAuth(r) {
		return sessionID, true
	}
	id, err := p.failover.SubagentRoute(r.Context(), sessionID, func() string { return topLevelModel(buffered) })
	if err != nil {
		p.refuseUnresolvedSentinel(w, sessionID, err)
		return "", false
	}
	return id, true
}

// dropBearersLocked forgets the sticky bearers of a target and of its subagent
// pool. The caller holds p.mu.
func (p *ProxyServer) dropBearersLocked(target string) {
	delete(p.sessionBearer, target)
	delete(p.sessionBearer, domain.ProxyTargetForSubagent(target))
}
