package tmux

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Runs real tmux servers: one where the machine's default one would be, for a
// user that does not exist, and one of its own.
func TestKillServerSparesTheServerOfTheChats_DaemonLifecycle(t *testing.T) {
	bin, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("no tmux")
	}
	// The name decides, so this one can't be in t.TempDir.
	usual := "/tmp/tmux-4294967294"
	if err := os.Mkdir(usual, 0o700); err != nil {
		t.Skip("the folder is there already: ", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(usual) })
	for _, tt := range []struct {
		name, socket string
		isKept       bool
	}{
		{"the usual server", filepath.Join(usual, "default"), true},
		{"a server of its own", filepath.Join(t.TempDir(), "s"), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			run := func(args ...string) error {
				return exec.CommandContext(context.Background(), bin, append([]string{"-f", "/dev/null", "-S", tt.socket}, args...)...).Run()
			}
			t.Cleanup(func() { _ = run("kill-serve") })
			client := NewClient(WithCommandFactory(func(ctx context.Context, _ string, args ...string) *exec.Cmd {
				return exec.CommandContext(ctx, bin, append([]string{"-f", "/dev/null", "-S", tt.socket}, args...)...)
			}))
			if err := client.NewSession(t.Context(), NewSessionOpts{Name: "boss-one", WorkDir: t.TempDir(), Command: []string{"sleep", "60"}}); err != nil {
				t.Fatal(err)
			}
			// As an agent in one of its panes does it.
			kill := exec.CommandContext(t.Context(), bin, "kill-server")
			kill.Env = append(os.Environ(), "TMUX="+tt.socket+",1,0", "TMUX_TMPDIR="+t.TempDir())
			out, _ := kill.CombinedOutput()
			if isKept := run("has-session", "-t", "=boss-one") == nil; isKept != tt.isKept || strings.Contains(string(out), "so it stays") != tt.isKept {
				t.Errorf("kept = %v, want %v; it said %q", isKept, tt.isKept, out)
			}
			if tt.isKept {
				if err := run("kill-serve"); err != nil || run("has-session", "-t", "=boss-one") == nil {
					t.Errorf("a person can't end it: %v", err)
				}
			}
		})
	}
}
