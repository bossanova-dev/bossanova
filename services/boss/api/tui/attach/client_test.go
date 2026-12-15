package attach

import "testing"

// The daemon reads an unset agent_name as "keep the session's agent", so an
// empty override must stay unset rather than arrive as an empty name.
func TestOperatorChatRequestSetsAgentOnlyWhenOverridden(t *testing.T) {
	if got := operatorChatRequest("sess", "agent-1", "", false); got.AgentName != nil {
		t.Fatalf("AgentName = %q, want unset for an empty override", got.GetAgentName())
	}
	got := operatorChatRequest("sess", "agent-1", "codex", true)
	if got.GetAgentName() != "codex" || !got.GetResume() || got.GetSessionId() != "sess" || got.GetAgentSessionId() != "agent-1" {
		t.Fatalf("request = %v, want session sess, chat agent-1, agent codex, resume", got)
	}
}
