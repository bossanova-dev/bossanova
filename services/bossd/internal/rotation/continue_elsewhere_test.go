package rotation

import (
	"context"
	"testing"
	"time"
)

func TestChatRotator_NoAccountLeftGoesToAnotherAgent_Chat_AC560405(t *testing.T) {
	now := time.Now()
	for _, kind := range []DecisionKind{DecisionAllExhausted, DecisionNoEligibleAgentAccount} {
		f := &fakeDeps{status: chatStatusLimited(), decision: Decision{Kind: kind, ResumeAt: now.Add(3 * time.Hour)}}
		r := f.rotator(&now)
		var asked string
		r.deps.ContinueElsewhere = func(_ context.Context, sessionID, agentSessionID string) bool {
			asked = sessionID + "/" + agentSessionID
			return true
		}
		r.OnChatStatus(testChatID, chatStatusLimited(), time.Time{})
		waitIdle(t, r)
		if asked != "sess-1/"+testChatID {
			t.Errorf("kind %v asked for %q", kind, asked)
		}
	}
}
