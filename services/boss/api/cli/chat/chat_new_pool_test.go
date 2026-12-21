package chat

import "testing"

// TestCLI_ChatNewPools_Accounts_AC301512: --pool and --subagent-pool reach the
// RecordChat request by presence, so an absent --subagent-pool inherits the
// session's and an explicit empty one pins the chat to the main pool; an empty
// --pool is refused before any request is sent.
func TestCLI_ChatNewPools_Accounts_AC301512(t *testing.T) {
	h := newChatHarness(t)
	if res := h.Run("chat", "new", "sess-aaa-111", "--pool", "zai", "--subagent-pool", "anthropic"); res.ExitCode != 0 {
		t.Fatalf("exit = %d (stderr: %s)", res.ExitCode, res.Stderr)
	}
	req := h.client.RecordChatCalls()[0]
	if req.Pool == nil || req.GetPool() != "zai" || req.SubagentPool == nil || req.GetSubagentPool() != "anthropic" {
		t.Fatalf("pool = %v, subagent_pool = %v", req.Pool, req.SubagentPool)
	}

	h = newChatHarness(t)
	if res := h.Run("chat", "new", "sess-aaa-111", "--subagent-pool="); res.ExitCode != 0 {
		t.Fatalf("exit = %d (stderr: %s)", res.ExitCode, res.Stderr)
	}
	req = h.client.RecordChatCalls()[0]
	if req.Pool != nil || req.SubagentPool == nil || req.GetSubagentPool() != "" {
		t.Fatalf("an explicit empty --subagent-pool must be present and empty, got pool=%v subagent_pool=%v", req.Pool, req.SubagentPool)
	}

	h = newChatHarness(t)
	if res := h.Run("chat", "new", "sess-aaa-111"); res.ExitCode != 0 {
		t.Fatalf("exit = %d (stderr: %s)", res.ExitCode, res.Stderr)
	}
	if req = h.client.RecordChatCalls()[0]; req.Pool != nil || req.SubagentPool != nil {
		t.Fatalf("omitted flags must stay unset, got %v %v", req.Pool, req.SubagentPool)
	}

	h = newChatHarness(t)
	if res := h.Run("chat", "new", "sess-aaa-111", "--pool="); res.ExitCode == 0 || len(h.client.RecordChatCalls()) != 0 {
		t.Fatalf("an empty --pool must be refused before a request is sent (exit %d, %d calls)", res.ExitCode, len(h.client.RecordChatCalls()))
	}
}
