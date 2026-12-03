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
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// fakeCodexShell runs /bin/sh -c "$script" instead of the real codex binary so
// ExitStatus tests can drive a usage-cap / auth / clean exit through the real
// PostExit hook without codex installed.
func fakeCodexShell(t *testing.T, script string) agentruntime.CommandFactory {
	t.Helper()
	return func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "/bin/sh", "-c", script)
	}
}

func waitExit(t *testing.T, s *Server, sid string) *bossanovav1.AgentExitStatusResponse {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		exit, err := s.ExitStatus(context.Background(), &bossanovav1.AgentExitStatusRequest{SessionId: sid})
		if err == nil && exit.IsComplete {
			return exit
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("never observed exit")
	return nil
}

func TestExitStatusPropagatesUsageLimited(t *testing.T) {
	isolateCaptureDir(t)
	dir := t.TempDir()
	logPath := filepath.Join(dir, "agent.log")
	r := NewRunner(zerolog.Nop(), WithCommandFactory(fakeCodexShell(t, "echo 'stream error: usage_limit_reached, resets at 15:00'; exit 1")))
	srv := &Server{logger: zerolog.Nop(), runner: r}

	start, err := srv.StartAgentRun(context.Background(), &bossanovav1.StartAgentRunRequest{WorkDir: dir, SessionId: "sid-cap", LogPath: logPath})
	if err != nil {
		t.Fatalf("StartAgentRun: %v", err)
	}
	exit := waitExit(t, srv, start.SessionId)

	if exit.GetFailureClass() != "usage_exhausted" {
		t.Errorf("FailureClass = %q, want usage_exhausted", exit.GetFailureClass())
	}
	if exit.GetResetAt() == nil {
		t.Error("ResetAt unset, want a parsed reset time for a 15:00 banner")
	}
	if exit.GetExitError() == "" {
		t.Error("ExitError empty, want the usage-limited message")
	}
}

func TestExitStatusUsageLimitedUnparseableResetOmitsResetAt(t *testing.T) {
	isolateCaptureDir(t)
	dir := t.TempDir()
	logPath := filepath.Join(dir, "agent.log")
	r := NewRunner(zerolog.Nop(), WithCommandFactory(fakeCodexShell(t, "echo 'stream error: usage_limit_reached, try again later'; exit 1")))
	srv := &Server{logger: zerolog.Nop(), runner: r}

	start, _ := srv.StartAgentRun(context.Background(), &bossanovav1.StartAgentRunRequest{WorkDir: dir, SessionId: "sid-cap2", LogPath: logPath})
	exit := waitExit(t, srv, start.SessionId)

	if exit.GetFailureClass() != "usage_exhausted" {
		t.Errorf("FailureClass = %q, want usage_exhausted", exit.GetFailureClass())
	}
	if exit.GetResetAt() != nil {
		t.Errorf("ResetAt = %v, want unset for an unparseable reset", exit.GetResetAt())
	}
}

func TestExitStatusPropagatesAuthInvalidated(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "agent.log")
	r := NewRunner(zerolog.Nop(), WithCommandFactory(fakeCodexShell(t, "echo 'HTTP error: 401 Unauthorized'; exit 1")))
	srv := &Server{logger: zerolog.Nop(), runner: r}

	start, _ := srv.StartAgentRun(context.Background(), &bossanovav1.StartAgentRunRequest{WorkDir: dir, SessionId: "sid-auth", LogPath: logPath})
	exit := waitExit(t, srv, start.SessionId)

	if exit.GetFailureClass() != "auth_invalidated" {
		t.Errorf("FailureClass = %q, want auth_invalidated", exit.GetFailureClass())
	}
	if exit.GetResetAt() != nil {
		t.Errorf("ResetAt = %v, want unset for an auth exit", exit.GetResetAt())
	}
	if exit.GetExitError() == "" {
		t.Error("ExitError empty, want the auth-required message")
	}
}

// refreshRejectedTail is the log tail codex wrote on host delta when its
// refresh token was rejected (2026-12-02): the refresh endpoint answered 400,
// workspace routing discovery answered 401, and the turn failed. Nothing in it
// matches the older "401 Unauthorized" marker, so the run exited "exit status
// 1" and the host filed a dead credential as transient for two days.
const refreshRejectedTail = `2026-12-02T01:09:39.916760Z ERROR codex_login::auth::manager: Failed to refresh token status=400 Bad Request
{"type":"error","message":"workspace routing discovery unauthorized (401)"}
2026-12-02T01:09:39.931122Z ERROR codex_login::auth::manager: Failed to refresh token status=400 Bad Request
{"type":"turn.failed","error":{"message":"workspace routing discovery unauthorized (401)"}}`

// TestExitStatusRefreshRejectedIsAuthInvalidated pins the delta outage: a
// rejected refresh token must surface as the auth-required sentinel, which the
// host classifies auth_invalid, rather than a bare "exit status 1".
func TestExitStatusRefreshRejectedIsAuthInvalidated(t *testing.T) {
	dir := t.TempDir()
	tailPath := filepath.Join(dir, "tail.txt")
	if err := os.WriteFile(tailPath, []byte(refreshRejectedTail+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(zerolog.Nop(), WithCommandFactory(fakeCodexShell(t, "cat '"+tailPath+"'; exit 1")))
	srv := &Server{logger: zerolog.Nop(), runner: r}

	start, err := srv.StartAgentRun(context.Background(), &bossanovav1.StartAgentRunRequest{WorkDir: dir, SessionId: "sid-refresh", LogPath: filepath.Join(dir, "agent.log")})
	if err != nil {
		t.Fatalf("StartAgentRun: %v", err)
	}
	exit := waitExit(t, srv, start.SessionId)

	if exit.GetFailureClass() != "auth_invalidated" {
		t.Errorf("FailureClass = %q, want auth_invalidated", exit.GetFailureClass())
	}
	if exit.GetExitError() != ErrAuthRequired.Error() {
		t.Errorf("ExitError = %q, want %q", exit.GetExitError(), ErrAuthRequired.Error())
	}
}

func TestExitStatusCleanExitLeavesNewFieldsUnset(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "agent.log")
	r := NewRunner(zerolog.Nop(), WithCommandFactory(fakeCodexShell(t, "echo done; exit 0")))
	srv := &Server{logger: zerolog.Nop(), runner: r}

	start, _ := srv.StartAgentRun(context.Background(), &bossanovav1.StartAgentRunRequest{WorkDir: dir, SessionId: "sid-clean", LogPath: logPath})
	exit := waitExit(t, srv, start.SessionId)

	if exit.FailureClass != nil {
		t.Errorf("FailureClass = %q, want unset on clean exit", exit.GetFailureClass())
	}
	if exit.GetResetAt() != nil {
		t.Errorf("ResetAt = %v, want unset on clean exit", exit.GetResetAt())
	}
	if exit.GetExitError() != "" {
		t.Errorf("ExitError = %q, want empty on clean exit", exit.GetExitError())
	}
}
