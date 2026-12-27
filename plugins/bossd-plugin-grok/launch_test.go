package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/recurser/bossalib/contract/plugin/agenterr"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// recordingScript keeps the argv, stdin and one variable a fake grok was given,
// then prints reply.
func recordingScript(t *testing.T, reply string) (script, dir string) {
	t.Helper()
	dir = t.TempDir()
	t.Setenv("BOSS_TEST_OUT", dir)
	writeFile(t, filepath.Join(dir, "reply"), reply)
	return `printf '%s\n' "$@" > "$BOSS_TEST_OUT/argv"; cat > "$BOSS_TEST_OUT/stdin"; printf '%s' "$GROK_AUTH_PATH" > "$BOSS_TEST_OUT/auth"; cat "$BOSS_TEST_OUT/reply"`, dir
}

func recorded(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

const endTurn = `{"type":"text","data":"ok"}` + "\n" + `{"type":"end","stopReason":"end_turn"}` + "\n"

func startRun(t *testing.T, s *Server, req *bossanovav1.StartAgentRunRequest) *bossanovav1.AgentExitStatusResponse {
	t.Helper()
	req.WorkDir, req.LogPath = t.TempDir(), filepath.Join(t.TempDir(), "run.log")
	resp, err := s.StartAgentRun(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, s, resp.GetSessionId())
	exit, err := s.ExitStatus(t.Context(), &bossanovav1.AgentExitStatusRequest{SessionId: resp.GetSessionId()})
	if err != nil || !exit.GetIsComplete() {
		t.Fatalf("exit = %v, %v", exit, err)
	}
	return exit
}

func TestStartAgentRunArguments(t *testing.T) {
	script, dir := recordingScript(t, endTurn)
	s, _ := newTestServer(t, WithCommandFactory(fakeGrok(script)), WithModel("grok-fallback"))
	const plan = "--line one\nline 'two'"
	exit := startRun(t, s, &bossanovav1.StartAgentRunRequest{
		Plan: plan, SessionId: sessionA, Effort: "high",
		ExtraEnv:                   map[string]string{"GROK_AUTH_PATH": "/accounts/a/auth.json"},
		UnattendedPermissionPolicy: &bossanovav1.UnattendedPermissionPolicy{WorktreePath: "/wt", AllowedCommandPrefixes: []string{"git", "make)"}},
	})
	if exit.GetExitError() != "" {
		t.Fatalf("exit error = %q", exit.GetExitError())
	}
	want := []string{
		"--prompt-file", "/dev/stdin", "--output-format", "streaming-json", "--trust", "--session-id", sessionA,
		"--model", "grok-fallback", "--effort", "high", "--permission-mode", "auto", "--allow", "Bash(git *)", "--allow", "Edit(/wt/**)",
	}
	if got := strings.Split(strings.TrimSpace(recorded(t, dir, "argv")), "\n"); !slices.Equal(got, want) {
		t.Errorf("argv = %q\nwant %q", got, want)
	}
	if got := recorded(t, dir, "stdin"); got != plan {
		t.Errorf("stdin = %q; want the plan", got)
	}
	if got := recorded(t, dir, "auth"); got != "/accounts/a/auth.json" {
		t.Errorf("account = %q; want the overlay's", got)
	}
}

func TestExitStatus(t *testing.T) {
	tests := []struct {
		name, script, kind, wantError string
	}{
		{"finished", `cat >/dev/null; echo '{"type":"end","stopReason":"end_turn"}'`, "", ""},
		{"needed an approval", `cat >/dev/null; echo '{"type":"end","stopReason":"cancelled"}'`, "", "needed an approval"},
		{"usage limit", `cat >/dev/null; echo '{"type":"error","message":"usage_limit: You have reached your usage limit. Resets in 2 hours."}'; exit 1`, agenterr.KindUsageExhausted.String(), "usage limit"},
		{"signed out", `cat >/dev/null; echo 'Not signed in. Run grok login to sign in.' >&2; exit 1`, agenterr.KindAuthInvalidated.String(), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := newTestServer(t, WithCommandFactory(fakeGrok(tt.script)))
			exit := startRun(t, s, &bossanovav1.StartAgentRunRequest{Plan: "go", SessionId: sessionA})
			if exit.GetFailureClass() != tt.kind || !strings.Contains(exit.GetExitError(), tt.wantError) || (tt.name == "finished") != (exit.GetExitError() == "") {
				t.Errorf("exit = %v; want class %q and %q", exit, tt.kind, tt.wantError)
			}
		})
	}
}

func buildCommand(t *testing.T, s *Server, req *bossanovav1.BuildInteractiveCommandRequest) *bossanovav1.BuildInteractiveCommandResponse {
	t.Helper()
	resp, err := s.BuildInteractiveCommand(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestBuildInteractiveCommand_Chat_AC538701(t *testing.T) {
	s, home := newTestServer(t)
	resp := buildCommand(t, s, &bossanovav1.BuildInteractiveCommandRequest{
		SessionId: sessionA, Model: "grok-4.6", AppendSystemPrompt: "You run in Bossanova.", InitialPrompt: "-fix the login",
	})
	want := []string{
		"env", "GROK_CLAUDE_HOOKS_ENABLED=false", "GROK_PROMPT_SUGGESTIONS=false", "grok", "--minimal", "--trust",
		"--session-id", sessionA, "--model", "grok-4.6", "--rules", "You run in Bossanova.", "--", "-fix the login",
	}
	if !slices.Equal(resp.GetArgv(), want) {
		t.Errorf("argv = %q\nwant %q", resp.GetArgv(), want)
	}
	if !resp.GetConsumesInitialInput() || !resp.GetCanConfirmDeliveryViaTranscript() || resp.GetReadyMarker() != grokReadyMarker {
		t.Errorf("response = %v; want a confirmable first message", resp)
	}

	command := buildCommand(t, s, &bossanovav1.BuildInteractiveCommandRequest{SessionId: sessionA, InitialCommand: "boss-build BOS-1"})
	if got := command.GetArgv(); got[len(got)-1] != "/boss-build BOS-1" {
		t.Errorf("argv = %q; want the skill as a slash command", got)
	}

	// Grok refuses --session-id for a session it already has.
	installSession(t, home, sessionB, "")
	reopened := buildCommand(t, s, &bossanovav1.BuildInteractiveCommandRequest{SessionId: sessionB})
	if !slices.Contains(reopened.GetArgv(), "--resume") {
		t.Errorf("argv = %q; want --resume for a session grok already has", reopened.GetArgv())
	}
}

func TestUntrustedProjectIsRefused_Chat_AC538704(t *testing.T) {
	s, _ := newTestServer(t, WithCommandFactory(fakeGrok(`exit 0`)))
	revoke := bossanovav1.ProjectTrustDecision_PROJECT_TRUST_DECISION_REVOKE
	_, headless := s.StartAgentRun(t.Context(), &bossanovav1.StartAgentRunRequest{WorkDir: t.TempDir(), ProjectTrust: revoke})
	_, interactive := s.BuildInteractiveCommand(t.Context(), &bossanovav1.BuildInteractiveCommandRequest{SessionId: sessionA, ProjectTrust: revoke})
	if status.Code(headless) != codes.FailedPrecondition || status.Code(interactive) != codes.FailedPrecondition {
		t.Errorf("headless = %v, interactive = %v; want both refused", headless, interactive)
	}
}

func TestSuggestPRTitle(t *testing.T) {
	script, dir := recordingScript(t, `{"text":"Add a Grok runner\n","stopReason":"end_turn"}`)
	s, _ := newTestServer(t, WithCommandFactory(fakeGrok(script)))
	resp, err := s.SuggestPRTitle(t.Context(), &bossanovav1.SuggestPRTitleRequest{WorkDir: t.TempDir(), GitLog: "feat: add runner", ShouldTrustProjectConfig: true})
	if err != nil || !resp.GetSupported() || resp.GetTitle() != "Add a Grok runner" {
		t.Fatalf("title = %v, %v", resp, err)
	}
	if !strings.Contains(recorded(t, dir, "stdin"), "feat: add runner") {
		t.Error("the commits did not reach grok")
	}
	untrusted, _ := s.SuggestPRTitle(t.Context(), &bossanovav1.SuggestPRTitleRequest{WorkDir: t.TempDir()})
	if untrusted.GetSupported() {
		t.Error("an untrusted repository's configuration was loaded for a title")
	}
}
