package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/contract/plugin/agentruntime"
)

const (
	sessionA = "11111111-2222-4333-8444-555555555555"
	sessionB = "66666666-7777-4888-9999-aaaaaaaaaaaa"
)

// fakeGrok runs script with /bin/sh in place of grok; the script sees grok's
// argv as "$@".
func fakeGrok(script string) agentruntime.CommandFactory {
	return func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "/bin/sh", append([]string{"-c", script, name}, args...)...)
	}
}

// newTestServer isolates HOME so the store never reads the developer's grok
// state, and returns the grok home it reads instead.
func newTestServer(t *testing.T, opts ...Option) (*Server, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".state"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".data"))
	t.Setenv("GROK_HOME", filepath.Join(home, ".grok"))
	return newServer(nil, zerolog.Nop(), opts...), filepath.Join(home, ".grok")
}

func waitRun(t *testing.T, s *Server, id string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = s.runner.Wait(ctx, s.runner.runKey(id))
	if ctx.Err() != nil {
		t.Fatalf("run %s never exited", id)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func paneCapture(t *testing.T, name string) []byte {
	t.Helper()
	return readTestdata(t, "panes/"+name+".txt")
}

// installSession writes a session's transcript under grok's home and returns
// the session's folder.
func installSession(t *testing.T, grokHome, id, transcript string) string {
	t.Helper()
	dir := filepath.Join(grokHome, "sessions", "%2Fsrc%2Fapp", id)
	writeFile(t, filepath.Join(dir, transcriptFile), transcript)
	return dir
}
