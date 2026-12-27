package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// TestLiveHeadlessRun drives the installed, signed-in grok and spends real
// model quota, so it runs only with GROK_LIVE=1:
//
//	GROK_LIVE=1 go test -run TestLive -v ./plugins/bossd-plugin-grok
func TestLiveHeadlessRun(t *testing.T) {
	if os.Getenv("GROK_LIVE") != "1" {
		t.Skip("set GROK_LIVE=1 to run against the installed grok")
	}
	s := newServer(nil, zerolog.Nop())
	workDir := t.TempDir()
	if out, err := exec.Command("git", "-C", workDir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	run, err := s.StartAgentRun(t.Context(), &bossanovav1.StartAgentRunRequest{
		WorkDir: workDir, Plan: "Reply with the single word ok.\nDo not use any tools.", LogPath: filepath.Join(t.TempDir(), "run.log"),
	})
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, s, run.GetSessionId())
	exit, _ := s.ExitStatus(t.Context(), &bossanovav1.AgentExitStatusRequest{SessionId: run.GetSessionId()})
	transcript, err := s.ReadTranscript(t.Context(), &bossanovav1.ReadTranscriptRequest{WorkDir: workDir, AgentSessionId: run.GetSessionId()})
	if err != nil || exit.GetExitError() != "" || transcript.GetFinalAssistantText() == "" {
		t.Fatalf("exit=%q final=%q err=%v; want a finished turn with a reply", exit.GetExitError(), transcript.GetFinalAssistantText(), err)
	}
}
