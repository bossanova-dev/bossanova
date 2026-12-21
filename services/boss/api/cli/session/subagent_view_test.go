package session

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// TestSubagentPoolReadBack_Accounts_AC301520: `boss show` and `boss chats`, in
// text and JSON, say where no-model subagents run, and tell a chat that
// inherits its session's pool from one pinned to the main pool.
func TestSubagentPoolReadBack_Accounts_AC301520(t *testing.T) {
	sess := &pb.Session{Id: "sess-1", SubagentPool: "deepseek", SubagentModel: "deepseek-chat"}
	if out := captureStdout(t, func() { printSessionShowHeader(sess) }); !strings.Contains(out, "Subagent: deepseek (deepseek-chat)") {
		t.Fatalf("show header missing the subagent line:\n%s", out)
	}
	if out := captureStdout(t, func() { printSessionShowHeader(&pb.Session{Id: "sess-2"}) }); !strings.Contains(out, "Subagent: main") {
		t.Fatalf("a session without a pool must read main:\n%s", out)
	}
	raw, err := json.Marshal(newSessionDetailJSON(sess))
	if err != nil {
		t.Fatal(err)
	}
	var detail map[string]any
	_ = json.Unmarshal(raw, &detail)
	if detail["subagent_pool"] != "deepseek" || detail["subagent_model"] != "deepseek-chat" {
		t.Fatalf("session JSON = %v / %v", detail["subagent_pool"], detail["subagent_model"])
	}

	main := ""
	chats := []*pb.AgentChat{
		{AgentSessionId: "inherits"},
		{AgentSessionId: "pinned-main", SubagentPool: &main},
		{AgentSessionId: "own", SubagentPool: ptrTo("zai"), SubagentModel: "glm-5.1"},
	}
	cmd := &cobra.Command{}
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	printChatsTable(cmd, chats, nil, false)
	table := buf.String()
	for _, want := range []string{"SUBAGENTS", "session", "main", "zai (glm-5.1)"} {
		if !strings.Contains(table, want) {
			t.Errorf("chats table missing %q:\n%s", want, table)
		}
	}

	raw, err = json.Marshal(newChatsJSON(chats, nil))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Chats []map[string]any `json:"chats"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if v, ok := out.Chats[0]["subagent_pool"]; !ok || v != nil {
		t.Errorf("an inheriting chat must read subagent_pool null, got %v (present %v)", v, ok)
	}
	if out.Chats[1]["subagent_pool"] != "" {
		t.Errorf("a chat pinned to the main pool must read \"\", got %v", out.Chats[1]["subagent_pool"])
	}
	if out.Chats[2]["subagent_pool"] != "zai" || out.Chats[2]["subagent_model"] != "glm-5.1" {
		t.Errorf("own pool chat = %v / %v", out.Chats[2]["subagent_pool"], out.Chats[2]["subagent_model"])
	}
}
