package attach

import (
	"context"
	"testing"

	bosspty "github.com/recurser/boss/internal/pty"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func strPtr(s string) *string { return &s }

// The daemon reads an unset agent_name as "keep the session's agent", so an
// empty override must stay unset rather than arrive as an empty name.
func TestOperatorChatRequestSetsAgentOnlyWhenOverridden(t *testing.T) {
	if got := operatorChatRequest("sess", "agent-1", "", false, chatPools{}); got.AgentName != nil {
		t.Fatalf("AgentName = %q, want unset for an empty override", got.GetAgentName())
	}
	got := operatorChatRequest("sess", "agent-1", "codex", true, chatPools{})
	if got.GetAgentName() != "codex" || !got.GetResume() || got.GetSessionId() != "sess" || got.GetAgentSessionId() != "agent-1" {
		t.Fatalf("request = %v, want session sess, chat agent-1, agent codex, resume", got)
	}
}

// The default of each pool step sends nothing, so the chat inherits its
// session's binding; an explicit empty subagent pool is sent, and is not the
// default; a resumed chat never carries a pool.
func TestOperatorChatRequestCarriesPoolsOnlyForANewChat(t *testing.T) {
	def := operatorChatRequest("sess", "agent-1", "", false, chatPools{})
	if def.Pool != nil || def.SubagentPool != nil {
		t.Fatalf("default request carries pool %v / subagent_pool %v, want neither", def.Pool, def.SubagentPool)
	}
	chosen := operatorChatRequest("sess", "agent-1", "", false, chatPools{pool: "glm", subagentPool: strPtr("anthropic")})
	if chosen.GetPool() != "glm" || chosen.GetSubagentPool() != "anthropic" {
		t.Fatalf("request = pool %q subagent_pool %q, want glm and anthropic", chosen.GetPool(), chosen.GetSubagentPool())
	}
	subOnly := operatorChatRequest("sess", "agent-1", "", false, chatPools{subagentPool: strPtr("glm")})
	if subOnly.Pool != nil || subOnly.GetSubagentPool() != "glm" {
		t.Fatalf("request = pool %v subagent_pool %q, want subagent_pool alone", subOnly.Pool, subOnly.GetSubagentPool())
	}
	resumed := operatorChatRequest("sess", "agent-1", "", true, chatPools{pool: "glm", subagentPool: strPtr("anthropic")})
	if resumed.Pool != nil || resumed.SubagentPool != nil {
		t.Fatalf("resumed request carries pool %v / subagent_pool %v, want neither", resumed.Pool, resumed.SubagentPool)
	}
}

// "Same as main agent" in a session that sets a subagent pool is the explicit
// empty subagent_pool, which the daemon reads as the chat's own main pool; an
// unset field would inherit the session's pool instead.
func TestOperatorChatRequestSendsAnExplicitEmptySubagentPool(t *testing.T) {
	got := operatorChatRequest("sess", "agent-1", "", false, chatPools{subagentPool: strPtr("")})
	if got.SubagentPool == nil || got.GetSubagentPool() != "" {
		t.Fatalf("subagent_pool = %v, want present and empty", got.SubagentPool)
	}
	if got.Pool != nil {
		t.Fatalf("pool = %v, want unset", got.Pool)
	}
	unset := operatorChatRequest("sess", "agent-1", "", false, chatPools{})
	if unset.SubagentPool != nil {
		t.Fatalf("subagent_pool = %v, want unset for the session default", unset.SubagentPool)
	}
}

type recordCapture struct {
	stubClient
	req *pb.RecordChatRequest
}

func (s *recordCapture) RecordChat(_ context.Context, req *pb.RecordChatRequest) (*pb.AgentChat, error) {
	s.req = req
	return &pb.AgentChat{TmuxSessionName: "boss-test-chat"}, nil
}

// The pool choice the chat picker hands over reaches the daemon request with its
// presence intact: unset stays unset and an explicit empty subagent pool stays
// present.
func TestAttachSendsTheChatPoolsItWasHanded(t *testing.T) {
	cases := []struct {
		name         string
		pool         string
		subagentPool *string
		wantPool     bool
		wantSub      *string
	}{
		{name: "session defaults", wantPool: false},
		{name: "same as main agent", subagentPool: strPtr(""), wantSub: strPtr("")},
		{name: "named subagent pool", subagentPool: strPtr("glm"), wantSub: strPtr("glm")},
		{name: "main pool and its subagents", pool: "zai", subagentPool: strPtr("anthropic"), wantPool: true, wantSub: strPtr("anthropic")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &recordCapture{}
			m := NewAttachModel(stub, context.Background(), bosspty.NewManager(), "session-1", "")
			m.SetOverridePools(tc.pool, tc.subagentPool)
			_, cmd := m.Update(attachReadyMsg{session: &pb.Session{Id: "session-1"}})
			if cmd == nil {
				t.Fatal("no RecordChat cmd")
			}
			cmd()
			if stub.req == nil {
				t.Fatal("RecordChat was not called")
			}
			if tc.wantPool != (stub.req.Pool != nil) || (tc.wantPool && stub.req.GetPool() != tc.pool) {
				t.Fatalf("pool = %v, want set=%v %q", stub.req.Pool, tc.wantPool, tc.pool)
			}
			switch {
			case tc.wantSub == nil && stub.req.SubagentPool != nil:
				t.Fatalf("subagent_pool = %q, want unset", stub.req.GetSubagentPool())
			case tc.wantSub != nil && (stub.req.SubagentPool == nil || stub.req.GetSubagentPool() != *tc.wantSub):
				t.Fatalf("subagent_pool = %v, want %q", stub.req.SubagentPool, *tc.wantSub)
			}
		})
	}
}
