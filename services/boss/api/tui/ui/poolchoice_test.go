package ui

import (
	"testing"

	"github.com/recurser/bossalib/agentcred"
)

// Anthropic is pinned first and the vendor pools follow alphabetically, even
// when a vendor name sorts before "Anthropic (rotating)".
func TestMainPoolOptionsPinAnthropicFirst(t *testing.T) {
	opts := MainPoolOptions([]agentcred.PoolSummary{{Name: "zai"}, {Name: "Abacus"}, {Name: "deepseek"}})
	var got []string
	for _, o := range opts {
		got = append(got, o.Label)
	}
	want := []string{poolLabelMainAnthropic, "Abacus", "deepseek", "zai"}
	if len(got) != len(want) {
		t.Fatalf("labels = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("labels = %v, want %v", got, want)
		}
	}
	if opts[0].Value != "" {
		t.Fatalf("first value = %q, want the default pool", opts[0].Value)
	}
}

func chatLabels(opts []PoolOption) []string {
	out := make([]string, len(opts))
	for i, o := range opts {
		out[i] = o.Label
	}
	return out
}

// A session whose main agent is on zai and whose subagents are on Anthropic: the
// default row follows the session, "Same as main agent" is explicit, and
// Anthropic is not offered twice.
func TestChatSubagentPoolOptionsForAnAnthropicSubagentSession(t *testing.T) {
	pools := []agentcred.PoolSummary{{Name: "zai"}, {Name: "glm"}}
	opts := ChatSubagentPoolOptions(pools, ChatInherit{MainPool: "zai", SubagentPool: "anthropic"}, "")
	want := []string{"Anthropic", "glm", "Same as main agent"}
	got := chatLabels(opts)
	if len(got) != len(want) {
		t.Fatalf("labels = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("labels = %v, want %v", got, want)
		}
	}
	if !opts[0].Inherit || opts[1].Inherit || opts[2].Value != "" || opts[2].Inherit {
		t.Fatalf("rows = %+v, want the default to inherit and Same as main agent to carry an empty value", opts)
	}
}

// The row that follows a vendor session reads like that vendor's own row, keys
// and health included, but still sends nothing.
func TestChatMainPoolOptionsNameTheSessionsPool(t *testing.T) {
	pools := []agentcred.PoolSummary{{Name: "glm", Keys: 1}, {Name: "zai", Keys: 2, Ready: 1, Health: "degraded"}}

	first := ChatMainPoolOptions(pools, ChatInherit{MainPool: "zai"})[0]
	if !first.Inherit || first.Label != "zai" || first.Pool == nil || first.Pool.Keys != 2 {
		t.Fatalf("first row = %+v, want an inheriting zai row with its keys", first)
	}
	first = ChatMainPoolOptions(pools, ChatInherit{})[0]
	if !first.Inherit || first.Label != "Anthropic" || first.Pool != nil {
		t.Fatalf("first row = %+v, want an inheriting Anthropic row", first)
	}
}
