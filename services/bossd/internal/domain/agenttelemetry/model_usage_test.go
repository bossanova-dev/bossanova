package agenttelemetry

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func writeTranscript(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func wantTokens(t *testing.T, label string, got TokenUsage, input, cacheRead, cacheCreation, output int64) {
	t.Helper()
	for _, c := range []struct {
		name string
		got  *int64
		want int64
	}{
		{"input", got.InputTokenCount, input},
		{"cache read", got.CacheReadTokenCount, cacheRead},
		{"cache creation", got.CacheCreationTokenCount, cacheCreation},
		{"output", got.OutputTokenCount, output},
	} {
		if c.got == nil {
			t.Errorf("%s %s tokens unreported, want %d", label, c.name, c.want)
		} else if *c.got != c.want {
			t.Errorf("%s %s tokens = %d, want %d", label, c.name, *c.got, c.want)
		}
	}
}

// claudeLine is one transcript line of an API message. Claude Code writes one
// line per content block and repeats the message's id and usage on each.
func claudeLine(ts, id, model string, input, cacheRead, cacheCreation, output int64) string {
	return `{"timestamp":"` + ts + `","type":"assistant","message":{"id":"` + id + `","model":"` + model +
		`","role":"assistant","content":[{"type":"text","text":"x"}],"usage":{"input_tokens":` + strconv.FormatInt(input, 10) +
		`,"cache_read_input_tokens":` + strconv.FormatInt(cacheRead, 10) +
		`,"cache_creation_input_tokens":` + strconv.FormatInt(cacheCreation, 10) +
		`,"output_tokens":` + strconv.FormatInt(output, 10) + `}}}`
}

func TestTallyClaudeSplitsParentAndSubagentByModel(t *testing.T) {
	dir := t.TempDir()
	parent := filepath.Join(dir, "sess.jsonl")
	writeTranscript(t, parent,
		// Usage rises across one message's lines as it streams; the last line's is the message's.
		claudeLine("2026-12-15T01:00:00Z", "msg_a", "claude-opus-5-5", 2, 100, 50, 10),
		claudeLine("2026-12-15T01:00:00Z", "msg_a", "claude-opus-5-5", 2, 100, 50, 20),
		claudeLine("2026-12-15T01:00:00Z", "msg_a", "claude-opus-5-5", 2, 100, 50, 30),
		claudeLine("2026-12-15T01:02:00Z", "msg_b", "claude-opus-5-5", 1, 200, 0, 5),
		claudeLine("2026-12-15T01:03:00Z", "msg_c", "<synthetic>", 0, 0, 0, 0),
	)
	subagents := filepath.Join(dir, "sess", "subagents")
	writeTranscript(t, filepath.Join(subagents, "agent-x.jsonl"),
		claudeLine("2026-12-15T01:01:00Z", "msg_s1", "claude-sonnet-5", 3, 10, 20, 7),
		claudeLine("2026-12-15T01:01:00Z", "msg_s1", "claude-sonnet-5", 3, 10, 20, 7),
		claudeLine("2026-12-15T01:01:30Z", "msg_s2", "claude-sonnet-5", 4, 40, 0, 8),
	)
	writeTranscript(t, filepath.Join(subagents, "agent-x.meta.json"), `{"parentAgentId":"sess","spawnDepth":1}`)

	counts, err := TallyClaudePath(parent)
	if err != nil {
		t.Fatalf("TallyClaudePath: %v", err)
	}
	if counts.Model != "claude-opus-5-5" {
		t.Errorf("parent model = %q, want claude-opus-5-5", counts.Model)
	}
	if counts.ParentModelCallCount != 2 || counts.ChildModelCallCount != 2 {
		t.Errorf("model calls = parent %d child %d, want 2/2 (one per message id, none for <synthetic>)", counts.ParentModelCallCount, counts.ChildModelCallCount)
	}
	if len(counts.Children) != 1 {
		t.Fatalf("children = %d, want 1", len(counts.Children))
	}
	child := counts.Children[0]
	if child.Model != "claude-sonnet-5" {
		t.Errorf("child model = %q, want claude-sonnet-5", child.Model)
	}
	wantTokens(t, "child", child.TokenUsage, 7, 50, 20, 15)
	wantTokens(t, "whole tree", counts.TokenUsage, 3+7, 300+50, 50+20, 35+15)
	wantTokens(t, "parent share", counts.Minus(child.TokenUsage), 3, 300, 50, 35)
}

func TestTallyClaudeResolvesTheModelThatServedMostCalls(t *testing.T) {
	counts, err := TallyClaude(strings.NewReader(strings.Join([]string{
		claudeLine("2026-12-15T01:00:00Z", "m1", "claude-sonnet-5", 1, 0, 0, 1),
		claudeLine("2026-12-15T01:01:00Z", "m2", "claude-opus-5-5", 1, 0, 0, 1),
		claudeLine("2026-12-15T01:02:00Z", "m3", "claude-opus-5-5", 1, 0, 0, 1),
	}, "\n")))
	if err != nil {
		t.Fatalf("TallyClaude: %v", err)
	}
	if counts.Model != "claude-opus-5-5" {
		t.Fatalf("model = %q, want the two-call claude-opus-5-5", counts.Model)
	}
}

func TestTallyClaudeWithoutUsageKindsLeavesThemUnreported(t *testing.T) {
	counts, err := TallyClaude(strings.NewReader(`{"timestamp":"2026-12-15T01:00:00Z","type":"assistant","message":{"role":"assistant","usage":{"output_tokens":4}}}`))
	if err != nil {
		t.Fatalf("TallyClaude: %v", err)
	}
	if counts.InputTokenCount != nil || counts.CacheReadTokenCount != nil || counts.CacheCreationTokenCount != nil {
		t.Fatalf("input kinds = %v/%v/%v, want unreported", counts.InputTokenCount, counts.CacheReadTokenCount, counts.CacheCreationTokenCount)
	}
	if counts.Model != "" {
		t.Fatalf("model = %q, want none", counts.Model)
	}
}

func TestTallyCodexReportsTurnModelAndUncachedInput(t *testing.T) {
	since := time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC)
	before := strconv.Quote(since.Add(-time.Minute).Format(time.RFC3339Nano))
	after := strconv.Quote(since.Add(time.Minute).Format(time.RFC3339Nano))
	counts, err := TallyCodexSince(strings.NewReader(strings.Join([]string{
		`{"timestamp":` + before + `,"type":"turn_context","payload":{"model":"gpt-6.1-sol","effort":"high"}}`,
		`{"timestamp":` + before + `,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":1000,"cached_input_tokens":600,"output_tokens":100}}}}`,
		`{"timestamp":` + after + `,"type":"response_item","payload":{"type":"message","role":"assistant"}}`,
		`{"timestamp":` + after + `,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":1500,"cached_input_tokens":900,"cache_write_input_tokens":50,"output_tokens":120}}}}`,
	}, "\n")), since)
	if err != nil {
		t.Fatalf("TallyCodexSince: %v", err)
	}
	if counts.Model != "gpt-6.1-sol" {
		t.Errorf("model = %q, want the turn model set before the window", counts.Model)
	}
	// Window growth: input 500 of which 300 cached and 50 cache-written.
	wantTokens(t, "codex", counts.TokenUsage, 150, 300, 50, 20)
}

func TestTallyCodexWithoutCacheWriteKeyLeavesItUnreported(t *testing.T) {
	counts, err := TallyCodex(strings.NewReader(
		`{"timestamp":"2026-12-15T01:00:00Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":100,"cached_input_tokens":60,"output_tokens":9}}}}`))
	if err != nil {
		t.Fatalf("TallyCodex: %v", err)
	}
	if counts.CacheCreationTokenCount != nil {
		t.Fatalf("cache creation = %d, want unreported", *counts.CacheCreationTokenCount)
	}
	if counts.InputTokenCount == nil || *counts.InputTokenCount != 40 {
		t.Fatalf("input = %v, want 40 uncached", counts.InputTokenCount)
	}
}

// A rollout file whose total restarted below the carried baseline restarted
// as a whole: every kind is the new total, not a mix of restarted kinds and
// kinds that happen to sit above their old value.
func TestTallyCodexRestartAppliesToEveryKind(t *testing.T) {
	carried := &codexTokenCount{InputTokens: 1000, CachedInputTokens: 100, OutputTokens: 50}
	counts, _, err := tallyCodexSinceContextWithBaseline(context.Background(), strings.NewReader(
		`{"timestamp":"2026-12-15T01:00:00Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":400,"cached_input_tokens":300,"output_tokens":20}}}}`),
		time.Time{}, time.Time{}, carried)
	if err != nil {
		t.Fatalf("tally: %v", err)
	}
	restarted := counts.TokenUsage
	restarted.CacheCreationTokenCount = int64Ptr(0)
	wantTokens(t, "restarted total", restarted, 100, 300, 0, 20)
}

func codexRollout(model string, replies int) []string {
	lines := []string{`{"timestamp":"2026-12-15T01:00:00Z","type":"turn_context","payload":{"model":"` + model + `"}}`}
	for range replies {
		lines = append(lines, `{"timestamp":"2026-12-15T01:00:01Z","type":"response_item","payload":{"type":"message","role":"assistant"}}`)
	}
	return lines
}

func TestTallyCodexPathsResolvesTheModelThatServedMostCalls(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "rollout-1.jsonl"), filepath.Join(dir, "rollout-2.jsonl")
	writeTranscript(t, first, codexRollout("gpt-6.1-sol", 3)...)
	writeTranscript(t, second, codexRollout("gpt-6.1-mini", 1)...)
	counts, err := TallyCodexPaths([]string{first, second})
	if err != nil {
		t.Fatalf("TallyCodexPaths: %v", err)
	}
	if counts.Model != "gpt-6.1-sol" {
		t.Fatalf("model = %q, want gpt-6.1-sol, which served 3 of 4 calls", counts.Model)
	}
}
