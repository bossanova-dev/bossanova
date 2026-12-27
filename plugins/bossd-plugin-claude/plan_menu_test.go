package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/recurser/bossalib/contract/plugin/claudetranscript"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

func readPane(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "panes", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func writeWaitingPlan(t *testing.T, plan string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".claude", "projects", claudetranscript.ProjectKey(answerWorkDir))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	line, err := json.Marshal(map[string]any{"type": "assistant", "message": map[string]any{
		"role": "assistant",
		"content": []any{map[string]any{
			"type": "tool_use", "id": "toolu_plan", "name": "ExitPlanMode", "input": map[string]any{"plan": plan},
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, answerSessionID+".jsonl"), append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPlanApprovalIsReadInTheChat_Chat_AC548901(t *testing.T) {
	q := readMenu(t, readPane(t, "permission/plan_2_1_358.txt"))
	if q.GetKind() != "permission" || q.GetTitle() != "Claude's plan" || q.GetText() != "Would you like to proceed?" {
		t.Fatalf("question = %v, want the plan's approval", q)
	}
	if !strings.HasPrefix(q.GetDetail(), "Context: ") || !strings.HasSuffix(q.GetDetail(), "reading the file.") || q.GetIsDetailTruncated() {
		t.Fatalf("detail = %q truncated %v, want the plan alone", q.GetDetail(), q.GetIsDetailTruncated())
	}
	if got := strings.Join(q.GetOptions(), "|"); got != "Yes, and use auto mode|Yes, manually approve edits" {
		t.Fatalf("options = %q", got)
	}
	if !q.GetHasFreeText() || q.GetFreeText() != "" || !q.GetIsAnswerable() {
		t.Fatalf("question = %v, want it answerable with words", q)
	}
	for _, name := range []string{"plan_narrow_2_1_358.txt", "plan_cut_off_2_1_358.txt"} {
		if q := readMenu(t, readPane(t, "permission/"+name)); !q.GetIsAnswerable() || !q.GetIsDetailTruncated() || strings.Contains(q.GetDetail(), "↓") {
			t.Fatalf("%s = %v, want an answerable plan marked cut off", name, q)
		}
	}
}

func TestPlanApprovalShowsTheWholePlan_Chat_AC548902(t *testing.T) {
	pane := readPane(t, "permission/plan_cut_off_2_1_358.txt")
	var b strings.Builder
	b.WriteString("**Context:** Add the line `goodbye` to `/tmp/zzq/proj2/notes.txt` (untracked in git). Only this file changes.\n\n")
	steps := []string{
		"Target only `/tmp/zzq/proj2/notes.txt`.", "The text to add is `goodbye`.", "Use `goodbye`, not `bye`.",
		"Add it as its own line.", "Place it at the end of the file.", "Keep all existing lines.", "Keep their order.",
		"Confirm that `notes.txt` exists.", "Stop.",
	}
	for i, step := range steps {
		fmt.Fprintf(&b, "%d. %s\n", i+1, step)
	}
	writeWaitingPlan(t, b.String())
	q := readChatMenu(t, pane)
	if q.GetDetail() != strings.TrimSpace(b.String()) || q.GetIsDetailTruncated() {
		t.Fatalf("detail = %q truncated %v, want the whole plan", q.GetDetail(), q.GetIsDetailTruncated())
	}
	if got := plan(t, planRequest(q.GetId(), pane, option(1))); len(got.GetInputs()) != 1 {
		t.Fatalf("plan = %v, want one key", got)
	}

	writeWaitingPlan(t, "Delete everything in the folder.")
	if q := readChatMenu(t, pane); !q.GetIsDetailTruncated() {
		t.Fatalf("detail = %q, want the pane's own part when the transcript holds another plan", q.GetDetail())
	}
	if got := plan(t, planRequest(q.GetId(), pane, option(1))); got.GetIsQuestionPending() {
		t.Fatalf("plan = %v, want an answer to another plan refused", got)
	}
}

func TestPlanApprovalTakesWhatToChange_Chat_AC548903(t *testing.T) {
	first, onFeedback := readPane(t, "permission/plan_2_1_358.txt"), readPane(t, "permission/plan_on_feedback_2_1_358.txt")
	typed := strings.Replace(onFeedback, "❯ 3. Tell Claude what to change", "❯ 3. Use another file", 1)

	for _, tc := range []struct {
		name, pane string
		answer     func(*bossanovav1.PlanQuestionAnswerRequest)
		want       []*bossanovav1.PaneInput
	}{
		{"words", first, words("Use one\nline"), []*bossanovav1.PaneInput{key("3"), paneText("Use one line"), key("Enter")}},
		{"words with the cursor on their row", onFeedback, words("Shorter"), []*bossanovav1.PaneInput{paneText("Shorter"), key("Enter")}},
		{"an option with the cursor on the words' row", onFeedback, option(0), []*bossanovav1.PaneInput{key("Up"), key("Up"), key("Enter")}},
		{"an option while someone types", typed, option(0), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := plan(t, planRequest(readMenu(t, tc.pane).GetId(), tc.pane, tc.answer))
			if !got.GetIsQuestionPending() || !proto.Equal(&bossanovav1.PlanQuestionAnswerResponse{Inputs: got.GetInputs()}, &bossanovav1.PlanQuestionAnswerResponse{Inputs: tc.want}) {
				t.Fatalf("plan = %v, want %v", got, tc.want)
			}
		})
	}
}

// Claude Code names a session once its plan is approved, and draws the name
// under every prompt after that. A web fetch and an outside tool ask in their
// own words.
func TestPromptsOfANamedSessionAreRead_Chat_AC548904(t *testing.T) {
	for name, want := range map[string]string{
		"permission/bash_named_2_1_358.txt":      "Bash command · Append bye line to notes.txt and print file contents",
		"permission/web_fetch_named_2_1_358.txt": "Fetch · Claude wants to fetch content from example.com",
		"permission/mcp_tool_2_1_358.txt":        "Tool use · notes — Add Note Tool: (MCP)",
		"askuserquestion/ask_named_2_1_358.txt":  "",
	} {
		q := readMenu(t, readPane(t, name))
		if q.GetTitle() != want || len(q.GetOptions()) < 2 || !q.GetIsAnswerable() {
			t.Errorf("%s = %v, want it answerable with title %q", name, q, want)
		}
	}
}
