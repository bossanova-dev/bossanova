package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/recurser/bossalib/contract/plugin/claudetranscript"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// cutOffCommand is the command behind bash_cut_off_2_1_358.txt, whose pane
// shows only its end.
func cutOffCommand(firstLine string) string {
	var b strings.Builder
	b.WriteString(firstLine + "\n")
	for i := range 120 {
		fmt.Fprintf(&b, "print('line %d of a long command that the dialog has to cut')\n", i)
	}
	b.WriteString("E\nrm -rf \"$X/thing\" && echo done")
	return b.String()
}

func writeWaitingCommands(t *testing.T, commands ...string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".claude", "projects", claudetranscript.ProjectKey(answerWorkDir))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var lines []string
	for i, command := range commands {
		line, err := json.Marshal(map[string]any{"type": "assistant", "message": map[string]any{
			"role": "assistant",
			"content": []any{map[string]any{
				"type": "tool_use", "id": fmt.Sprintf("toolu_%d", i), "name": "Bash",
				"input": map[string]any{"command": command, "description": "Run a long script"},
			}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, string(line))
	}
	if err := os.WriteFile(filepath.Join(dir, answerSessionID+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readChatMenu(t *testing.T, pane string) *bossanovav1.ChatQuestion {
	t.Helper()
	resp, err := (&Server{}).ReadQuestionMenu(t.Context(), &bossanovav1.ReadQuestionMenuRequest{
		PaneContent: []byte(pane), WorkDir: answerWorkDir, AgentSessionId: answerSessionID,
	})
	if err != nil {
		t.Fatal(err)
	}
	return resp.GetQuestion()
}

func TestPermissionPromptShowsTheWholeCommand_Chat_AC544402(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "panes", "permission", "bash_cut_off_2_1_358.txt"))
	if err != nil {
		t.Fatal(err)
	}
	pane := string(raw)
	command := cutOffCommand("python3 - <<'E'")

	t.Run("from the transcript", func(t *testing.T) {
		writeWaitingCommands(t, "ls", command)
		q := readChatMenu(t, pane)
		if q.GetDetail() != command || q.GetIsDetailTruncated() {
			t.Fatalf("detail = %.80q… truncated %v, want the whole command", q.GetDetail(), q.GetIsDetailTruncated())
		}
		if want := "Bash command · Run a long script"; q.GetTitle() != want {
			t.Fatalf("title = %q, want %q", q.GetTitle(), want)
		}
		if got := q.GetOptions()[2]; got != "No" {
			t.Fatalf("last option = %q, want No", got)
		}
		for _, id := range []string{q.GetId(), readMenu(t, pane).GetId()} {
			if got := plan(t, planRequest(id, pane, option(0))); len(got.GetInputs()) != 1 {
				t.Fatalf("plan for %s = %v, want one key", id, got)
			}
		}
	})

	t.Run("not when two waiting commands end alike", func(t *testing.T) {
		writeWaitingCommands(t, command, cutOffCommand("rm -rf / <<'E'"))
		if q := readChatMenu(t, pane); !q.GetIsDetailTruncated() {
			t.Fatalf("detail = %.80q…, want it marked cut off", q.GetDetail())
		}
	})

	t.Run("an answer to another command with the same end is refused", func(t *testing.T) {
		writeWaitingCommands(t, command)
		id := readChatMenu(t, pane).GetId()
		writeWaitingCommands(t, cutOffCommand("rm -rf / <<'E'"))
		if got := plan(t, planRequest(id, pane, option(0))); got.GetIsQuestionPending() || len(got.GetInputs()) != 0 {
			t.Fatalf("plan = %v, want not pending", got)
		}
	})
}

// Claude Code counts down on the prompt of an unattended session. The answer
// always arrives after the count has moved.
func TestPlanQuestionAnswer_PermissionCountdownMoves_Chat_AC544401(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "panes", "permission", "bash_2_1_358.txt"))
	if err != nil {
		t.Fatal(err)
	}
	const caution = " A variable in this command can't be checked before it runs\n"
	at := func(left string) string {
		pane := strings.Replace(string(raw), caution,
			caution+"\n ⚠ Claude Code will automatically block this request in "+left+", to avoid holding up an\n unattended session\n", 1)
		if pane == string(raw) {
			t.Fatal("the caution was not found")
		}
		return pane
	}
	q := readMenu(t, at("1:44"))
	if !strings.Contains(q.GetWarning(), "in 1:44, to avoid holding up an unattended session") {
		t.Fatalf("warning = %q, want it word for word", q.GetWarning())
	}
	for _, left := range []string{"1:43", "0:09", "59s", "2 minutes"} {
		if got := plan(t, planRequest(q.GetId(), at(left), option(0))); len(got.GetInputs()) != 1 {
			t.Fatalf("plan at %s = %v, want one key", left, got)
		}
	}
}
