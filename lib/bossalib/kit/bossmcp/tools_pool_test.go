package bossmcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func callToolResult(t *testing.T, backend *fakeBackend, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	cs := newConnectedClient(t, backend, Options{})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	return res
}

func callTool(t *testing.T, backend *fakeBackend, name string, args map[string]any) {
	t.Helper()
	res := callToolResult(t, backend, name, args)
	if res.IsError {
		t.Fatalf("%s error: %s", name, textOf(t, res))
	}
}

// TestPoolArgumentsReachTheDaemon_Accounts_AC301515: the pool arguments of
// create_session, start_chat and switch_account arrive in the request, and an
// omitted one stays unset (the daemon reads presence, not value).
func TestPoolArgumentsReachTheDaemon_Accounts_AC301515(t *testing.T) {
	t.Run("create_session", func(t *testing.T) {
		var got *pb.CreateSessionRequest
		backend := &fakeBackend{createSession: func(_ context.Context, req *pb.CreateSessionRequest) (*CreateSessionResult, error) {
			got = req
			return &CreateSessionResult{Session: &pb.Session{Id: "s"}}, nil
		}}
		callTool(t, backend, "create_session", map[string]any{"repo_id": "r", "prompt": "p", "title": "T", "pool": "zai", "subagent_pool": "anthropic"})
		if got.Pool == nil || *got.Pool != "zai" || got.SubagentPool == nil || *got.SubagentPool != "anthropic" {
			t.Fatalf("pool = %v, subagent_pool = %v", got.Pool, got.SubagentPool)
		}
		callTool(t, backend, "create_session", map[string]any{"repo_id": "r", "prompt": "p", "title": "T"})
		if got.Pool != nil || got.SubagentPool != nil {
			t.Fatalf("omitted pool arguments must stay unset, got %v %v", got.Pool, got.SubagentPool)
		}
	})
	t.Run("start_chat", func(t *testing.T) {
		var got *pb.RecordChatRequest
		backend := &fakeBackend{recordChat: func(_ context.Context, req *pb.RecordChatRequest) (*pb.AgentChat, error) {
			got = req
			return &pb.AgentChat{TmuxSessionName: "tmux"}, nil
		}}
		callTool(t, backend, "start_chat", map[string]any{"session_id": "s", "pool": "zai", "subagent_pool": ""})
		if got.Pool == nil || *got.Pool != "zai" || got.SubagentPool == nil || *got.SubagentPool != "" {
			t.Fatalf("an explicit empty subagent_pool must survive as present-empty, got pool=%v subagent_pool=%v", got.Pool, got.SubagentPool)
		}
		callTool(t, backend, "start_chat", map[string]any{"session_id": "s"})
		if got.Pool != nil || got.SubagentPool != nil {
			t.Fatalf("omitted pool arguments must stay unset, got %v %v", got.Pool, got.SubagentPool)
		}
	})
	t.Run("switch_account", func(t *testing.T) {
		var got *pb.SwitchSessionAgentAccountRequest
		backend := &fakeBackend{switchSessionAccount: func(_ context.Context, req *pb.SwitchSessionAgentAccountRequest) (*pb.SwitchSessionAgentAccountResponse, error) {
			got = req
			return &pb.SwitchSessionAgentAccountResponse{}, nil
		}}
		callTool(t, backend, "switch_account", map[string]any{"session_id": "s", "subagent_pool": "deepseek"})
		if got.SubagentPool == nil || *got.SubagentPool != "deepseek" || got.AccountId != "" {
			t.Fatalf("subagent_pool = %v account = %q, want the pool alone", got.SubagentPool, got.AccountId)
		}
		got = nil
		if res := callToolResult(t, backend, "switch_account", map[string]any{"session_id": "s"}); !res.IsError || got != nil {
			t.Fatalf("a switch with neither account_id nor subagent_pool must be refused before the daemon, got %+v / %+v", res, got)
		}
		callTool(t, backend, "switch_account", map[string]any{"session_id": "s", "account_id": "work"})
		if got.SubagentPool != nil {
			t.Fatalf("omitted subagent_pool must stay unset, got %v", *got.SubagentPool)
		}
	})
}

// TestCodexSessionSubagentPoolReachesTheDaemon_Accounts_AC301530: create_session
// for a Codex session carries subagent_pool beside its agent, so the daemon can
// bind the pool its Claude children run on; the MCP layer never filters by agent.
func TestCodexSessionSubagentPoolReachesTheDaemon_Accounts_AC301530(t *testing.T) {
	var got *pb.CreateSessionRequest
	backend := &fakeBackend{createSession: func(_ context.Context, req *pb.CreateSessionRequest) (*CreateSessionResult, error) {
		got = req
		return &CreateSessionResult{Session: &pb.Session{Id: "s"}}, nil
	}}
	callTool(t, backend, "create_session", map[string]any{"repo_id": "r", "prompt": "p", "title": "T", "agent": "codex", "subagent_pool": "zai"})
	if got.GetAgentName() != "codex" || got.SubagentPool == nil || *got.SubagentPool != "zai" || got.Pool != nil {
		t.Fatalf("agent = %q, subagent_pool = %v, pool = %v", got.GetAgentName(), got.SubagentPool, got.Pool)
	}
}

// TestSubagentPoolReadsBackThroughMCP_Accounts_AC301520: get_session and
// list_chats carry the subagent pool and model id, so an agent or UI can show
// them, and an inheriting chat stays distinguishable from one pinned to the
// main pool.
func TestSubagentPoolReadsBackThroughMCP_Accounts_AC301520(t *testing.T) {
	main := ""
	backend := &fakeBackend{
		getSession: func(context.Context, string) (*pb.Session, error) {
			return &pb.Session{Id: "s", SubagentPool: "deepseek", SubagentModel: "deepseek-chat"}, nil
		},
		listChats: func(context.Context, string) ([]*pb.AgentChat, error) {
			own := "zai"
			return []*pb.AgentChat{
				{AgentSessionId: "inherits"},
				{AgentSessionId: "pinned-main", SubagentPool: &main},
				{AgentSessionId: "own", SubagentPool: &own, SubagentModel: "glm-5.1"},
			}, nil
		},
	}
	cs := newConnectedClient(t, backend, Options{})
	text := func(name string, args map[string]any) string {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %v", name, err, res)
		}
		return textOf(t, res)
	}
	if out := text("get_session", map[string]any{"id": "s"}); !strings.Contains(out, `"subagent_pool": "deepseek"`) || !strings.Contains(out, `"subagent_model": "deepseek-chat"`) {
		t.Fatalf("get_session output has no subagent pool:\n%s", out)
	}
	var chats []map[string]any
	if err := json.Unmarshal([]byte(text("list_chats", map[string]any{"session_id": "s"})), &chats); err != nil {
		t.Fatal(err)
	}
	if _, present := chats[0]["subagent_pool"]; present {
		t.Errorf("an inheriting chat must omit subagent_pool, got %v", chats[0]["subagent_pool"])
	}
	if v, present := chats[1]["subagent_pool"]; !present || v != "" {
		t.Errorf("a chat pinned to the main pool must carry an empty subagent_pool, got %v (present %v)", v, present)
	}
	if chats[2]["subagent_pool"] != "zai" || chats[2]["subagent_model"] != "glm-5.1" {
		t.Errorf("own pool chat = %v / %v", chats[2]["subagent_pool"], chats[2]["subagent_model"])
	}
}
