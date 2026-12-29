package rotation

import "context"

// continueElsewhere gives the start of another agent time of its own, since the
// decision before it may have used most of this one's.
func (r *ChatRotator) continueElsewhere(sessionID, agentSessionID string) {
	if r.deps.ContinueElsewhere == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), rotateTimeout)
	defer cancel()
	r.deps.ContinueElsewhere(ctx, sessionID, agentSessionID)
}
