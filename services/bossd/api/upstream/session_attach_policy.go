package upstream

import (
	"context"
)

// Retain revocation until the stream ends: the writer may still have queued
// chunks after the pump finishes, even if sharing has since been re-enabled.
type sessionAttachState struct {
	cancel    context.CancelFunc
	done      chan struct{}
	sessionID string
	revoked   bool // guarded by sessionAttachMu
}

// sessionAttachRefusal names the local rule that refuses the plaintext session
// attach stream for sessionID, or "" while it may flow. The stream is never
// sealed, so private and cloud_terminals approved both refuse it.
func (c *StreamClient) sessionAttachRefusal(ctx context.Context, sessionID string) string {
	object, err := CommandTargetObject{}, errCommandTarget
	if c.targetObjects != nil {
		object, err = c.targetObjects.GetTarget(ctx, "session", sessionID)
	}
	if err != nil || object.RepoID == "" {
		return terminalPrivateReason
	}
	mode, terminals := terminalPolicyFor(ctx, c.cloudControl, object.RepoID)
	switch {
	case !privateAllowed(mode, false):
		return terminalPrivateReason
	case !terminalsAllowed(terminals, false):
		return terminalApprovedOnlyReason
	}
	return ""
}

func (c *StreamClient) allowSessionAttach(ctx context.Context, commandID, sessionID string) bool {
	c.sessionAttachMu.Lock()
	registered := c.sessionAttaches[commandID]
	if registered != nil {
		sessionID = registered.sessionID
	}
	c.sessionAttachMu.Unlock()
	refused := c.sessionAttachRefusal(ctx, sessionID) != ""
	c.sessionAttachMu.Lock()
	defer c.sessionAttachMu.Unlock()
	state := c.sessionAttaches[commandID]
	if refused {
		if state != nil {
			state.revoked = true
			state.cancel()
		}
		return false
	}
	return state == nil || !state.revoked
}

// Join pumps before the shared outbound channel is closed.
func (c *StreamClient) cancelAndWaitSessionAttaches() {
	c.sessionAttachMu.Lock()
	states := make([]*sessionAttachState, 0, len(c.sessionAttaches))
	for _, state := range c.sessionAttaches {
		state.cancel()
		states = append(states, state)
	}
	c.sessionAttachMu.Unlock()
	for _, state := range states {
		<-state.done
	}
}
