package tmux

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func TestServeOverridesInheritedRemainOnExit(t *testing.T) {
	factory := &mockCommandFactory{}
	client := NewClient(WithCommandFactory(factory.factory))
	if err := client.NewSession(context.Background(), NewSessionOpts{Name: "boss-repo-session-serve", WorkDir: t.TempDir(), Command: []string{"true"}, ExitOnCompletion: true}); err != nil {
		t.Fatal(err)
	}
	want := []string{"tmux", "set-option", "-t", "boss-repo-session-serve", "remain-on-exit", "off"}
	if !slices.ContainsFunc(factory.calls, func(got []string) bool { return slices.Equal(got, want) }) {
		t.Fatalf("serve pane inherits server retain option: %v", factory.calls)
	}
}

func TestServeRetentionFailureDoesNotLeavePane(t *testing.T) {
	for _, alive := range []bool{true, false} {
		t.Run(fmt.Sprint(alive), func(t *testing.T) {
			factory := &mockCommandFactory{}
			killed := false
			client := NewClient(WithCommandFactory(func(ctx context.Context, name string, args ...string) *exec.Cmd {
				if slices.Equal(args, []string{"set-option", "-t", "serve", "remain-on-exit", "off"}) {
					return exec.CommandContext(ctx, "false")
				}
				if len(args) > 0 && args[0] == "has-session" && !alive {
					return exec.CommandContext(ctx, "sh", "-c", "echo \"can't find session\" >&2; exit 1")
				}
				if len(args) > 0 && args[0] == "kill-session" {
					killed = true
				}
				return factory.factory(ctx, name, args...)
			}))
			err := client.NewSession(context.Background(), NewSessionOpts{Name: "serve", WorkDir: t.TempDir(), Command: []string{"true"}, ExitOnCompletion: true})
			if (err != nil) != alive || killed != alive {
				t.Fatalf("alive=%v error=%v killed=%v", alive, err, killed)
			}
		})
	}
}

func TestServeChecksPaneAfterDisablingRetention(t *testing.T) {
	for _, tc := range []struct {
		name      string
		probe     string
		isMissing bool
		wantError bool
		wantKill  bool
	}{
		{name: "retained dead pane", probe: "echo 1", wantKill: true},
		{name: "live pane", probe: "echo 0"},
		{name: "probe failed", probe: "false", wantError: true, wantKill: true},
		{name: "exited during probe", probe: "false", isMissing: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			factory := &mockCommandFactory{}
			killed := false
			client := NewClient(WithCommandFactory(func(ctx context.Context, name string, args ...string) *exec.Cmd {
				if slices.Equal(args, []string{"display-message", "-p", "-t", "serve", "#{pane_dead}"}) {
					return exec.CommandContext(ctx, "sh", "-c", tc.probe)
				}
				if len(args) > 0 && args[0] == "has-session" && tc.isMissing {
					return exec.CommandContext(ctx, "sh", "-c", "echo \"can't find session\" >&2; exit 1")
				}
				if len(args) > 0 && args[0] == "kill-session" {
					killed = true
				}
				return factory.factory(ctx, name, args...)
			}))
			err := client.NewSession(t.Context(), NewSessionOpts{Name: "serve", WorkDir: t.TempDir(), Command: []string{"true"}, ExitOnCompletion: true})
			if (err != nil) != tc.wantError || killed != tc.wantKill {
				t.Fatalf("error=%v killed=%v, want error=%v kill=%v", err, killed, tc.wantError, tc.wantKill)
			}
		})
	}
}

// Runs a real tmux, on a server of its own: the pipe has to be there before a command that
// fails at once has printed.
func TestServeKeepsTheOutputOfACommandThatFailsAtOnce(t *testing.T) {
	bin, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("no tmux")
	}
	socket := filepath.Join(t.TempDir(), "s")
	client := NewClient(WithCommandFactory(func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, bin, append([]string{"-f", "/dev/null", "-S", socket}, args...)...)
	}))
	t.Cleanup(func() { _ = exec.Command(bin, "-S", socket, "kill-server").Run() })
	// Reading a named pipe waits for the output to be written.
	path := filepath.Join(t.TempDir(), "it's a #1 pipe")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := client.NewSession(t.Context(), NewSessionOpts{Name: "boss-serve", WorkDir: t.TempDir(), Command: []string{"sh", "-c", "echo port in use >&2; exit 1"}, ExitOnCompletion: true, OutputTail: path}); err != nil {
		t.Fatal(err)
	}
	output, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(output), "port in use") {
		t.Fatalf("kept %q, %v", output, err)
	}
}
