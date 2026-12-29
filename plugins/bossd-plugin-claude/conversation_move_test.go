package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/contract/plugin/claudetranscript"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestConversationMovesToAnotherWorkDir_Sessions_AC561006(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	const id = "11111111-2222-4333-8444-555555555555"
	from, to := filepath.Join(home, "here", "wt"), filepath.Join(home, "there", "wt")
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	project := func(dir string) string {
		return filepath.Join(home, ".claude", "projects", claudetranscript.ProjectKey(dir))
	}
	write(filepath.Join(project(from), id+".jsonl"), "talk\n")
	write(filepath.Join(project(from), id, "subagents", "agent-1.jsonl"), "helper\n")
	write(filepath.Join(project(from), "another.jsonl"), "not this chat\n")

	s := newServer(nil, zerolog.Nop())
	out, err := s.ExportConversation(t.Context(), &bossanovav1.ExportConversationRequest{WorkDir: from, AgentSessionId: id})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.GetFiles()) != 2 {
		t.Fatalf("exported %v; want the transcript and the subagent's", out.GetFiles())
	}
	carried := t.TempDir()
	for _, file := range out.GetFiles() {
		data, err := os.ReadFile(file.GetPath())
		if err != nil {
			t.Fatal(err)
		}
		write(filepath.Join(carried, file.GetName()), string(data))
	}
	if in, err := s.ImportConversation(t.Context(), &bossanovav1.ImportConversationRequest{
		WorkDir: to, AgentSessionId: id, PreviousWorkDir: from, Directory: carried,
	}); err != nil || !in.GetIsImported() {
		t.Fatalf("import = %v, %v", in, err)
	}
	for name, want := range map[string]string{id + ".jsonl": "talk\n", id + "/subagents/agent-1.jsonl": "helper\n"} {
		got, err := os.ReadFile(filepath.Join(project(to), name))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", name, got, err, want)
		}
	}
}
