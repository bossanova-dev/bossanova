package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestConversationMovesToAnotherWorkDir_Sessions_AC561006(t *testing.T) {
	here, there := t.TempDir(), t.TempDir()
	const id = "11111111-2222-4333-8444-555555555555"
	const name = "2026/12/29/rollout-2026-12-29T06-00-00-" + id + ".jsonl"
	content := strings.Join([]string{
		`{"timestamp":"2026-12-29T06:00:00Z","type":"session_meta","payload":{"id":"` + id + `","cwd":"/here/wt","originator":"codex-tui"}}`,
		`{"timestamp":"2026-12-29T06:00:01Z","type":"turn_context","payload":{"cwd":"/here/wt","model":"m"}}`,
		`{"timestamp":"2026-12-29T06:00:02Z","type":"event_msg","payload":{"type":"user_message","message":"the \"cwd\" is /here/wt"}}`,
		`{"timestamp":"2026-12-29T06:00:03Z","type":"world_state","payload":{"state":{"cwd":"/here/wt"}}}`,
		`{"timestamp":"2026-12-29T06:00:04Z","type":"event_msg","payload":{"type":"thread_settings_applied","thread_settings":{"cwd":"/here/wt","runtime_workspace_roots":["/here/wt/sub","/here/wtx"]}}}`,
	}, "\n") + "\n"
	path := filepath.Join(here, "sessions", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newServer(nil, zerolog.Nop())
	t.Setenv("CODEX_HOME", here)
	out, err := s.ExportConversation(t.Context(), &bossanovav1.ExportConversationRequest{WorkDir: "/here/wt", AgentSessionId: id})
	if err != nil || len(out.GetFiles()) != 1 || out.GetFiles()[0].GetName() != name || out.GetFiles()[0].GetPath() != path {
		t.Fatalf("exported %v, %v", out.GetFiles(), err)
	}

	t.Setenv("CODEX_HOME", there)
	if in, err := s.ImportConversation(t.Context(), &bossanovav1.ImportConversationRequest{
		WorkDir: "/there/wt", AgentSessionId: id, PreviousWorkDir: "/here/wt", Directory: filepath.Join(here, "sessions"),
	}); err != nil || !in.GetIsImported() {
		t.Fatalf("import = %v, %v", in, err)
	}
	if !transcriptExists("/there/wt", id) {
		t.Error("the conversation is not found in the new folder")
	}
	got, err := os.ReadFile(filepath.Join(there, "sessions", name))
	if err != nil {
		t.Fatal(err)
	}
	lines, before := strings.Split(string(got), "\n"), strings.Split(content, "\n")
	// What the model was told stays, so that Codex tells it of the new folder.
	if len(lines) != len(before) || !strings.Contains(lines[1], `"cwd":"/there/wt"`) || lines[2] != before[2] || lines[3] != before[3] ||
		!strings.Contains(lines[4], `"cwd":"/there/wt"`) || !strings.Contains(lines[4], `["/there/wt/sub","/here/wtx"]`) {
		t.Errorf("imported rollout:\n%s", got)
	}
}
