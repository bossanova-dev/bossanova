package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestARunIsReadBackFromItsTranscript_Chat_AC540501(t *testing.T) {
	s := newTestServer(t, "signed-in")
	exit := runTurn(t, s, &bossanovav1.StartAgentRunRequest{Plan: "hello there", Model: "deep"})
	if exit.GetExitError() != "" {
		t.Fatalf("exit error = %q", exit.GetExitError())
	}
	read, err := s.ReadTranscript(t.Context(), &bossanovav1.ReadTranscriptRequest{AgentSessionId: chatID})
	if err != nil {
		t.Fatal(err)
	}
	if got := read.GetFinalAssistantText(); got != "You said: hello there" {
		t.Errorf("reply = %q", got)
	}
	if n := len(read.GetMessages()); n < 2 || read.GetMessages()[n-2].GetText() != "hello there" {
		t.Errorf("messages = %v", read.GetMessages())
	}
	tally, err := s.TallyAgentRunUsage(t.Context(), &bossanovav1.TallyAgentRunUsageRequest{AgentSessionId: chatID})
	if err != nil || tally.GetOutputTokenCount() != 7 {
		t.Errorf("tally = %v, %v", tally, err)
	}
	last, err := s.LastTurnIsUser(t.Context(), &bossanovav1.LastTurnIsUserRequest{AgentSessionId: chatID})
	if err != nil || last.GetIsUser() {
		t.Errorf("last turn = %v, %v", last, err)
	}
}

// A run nobody watches may only do what its policy names.
func TestAnUnattendedRunFollowsItsPolicy(t *testing.T) {
	policy := &bossanovav1.UnattendedPermissionPolicy{AllowedCommandPrefixes: []string{"git"}}
	for command, want := range map[string]string{"git status": "yes", "git status; rm -r x": "no", "rm -r x": "no"} {
		t.Run(command, func(t *testing.T) {
			s := newTestServer(t, "signed-in")
			runTurn(t, s, &bossanovav1.StartAgentRunRequest{Plan: "run " + command, UnattendedPermissionPolicy: policy})
			read, err := s.ReadTranscript(t.Context(), &bossanovav1.ReadTranscriptRequest{AgentSessionId: chatID})
			if err != nil || read.GetFinalAssistantText() != want {
				t.Errorf("answer = %q, %v; want %q", read.GetFinalAssistantText(), err, want)
			}
		})
	}
}

// A chat's list of allowed commands does not mean nobody is there to ask.
func TestAChatWithAPolicyStillAsks(t *testing.T) {
	s := newTestServer(t, "signed-in")
	resp, err := s.BuildInteractiveCommand(t.Context(), &bossanovav1.BuildInteractiveCommandRequest{
		SessionId: chatID, UnattendedPermissionPolicy: &bossanovav1.UnattendedPermissionPolicy{AllowedCommandPrefixes: []string{"git"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	argv := strings.Join(resp.GetArgv(), " ")
	if strings.Contains(argv, "nobody_watches") || !strings.Contains(argv, "git") {
		t.Errorf("argv = %s", argv)
	}
}

func TestAUsageLimitEndsTheRunWithItsResetTime(t *testing.T) {
	exit := runTurn(t, newTestServer(t, "signed-in"), &bossanovav1.StartAgentRunRequest{Plan: "limit"})
	want := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	if exit.GetFailureClass() == "" || !exit.GetResetAt().AsTime().Equal(want) {
		t.Errorf("exit = %v", exit)
	}
}

func TestModelsComeFromTheAgent(t *testing.T) {
	resp, err := newTestServer(t, "signed-in").ListModels(t.Context(), &bossanovav1.ListModelsRequest{})
	if err != nil || len(resp.GetModels()) != 2 {
		t.Fatalf("models = %v, %v", resp, err)
	}
	if m := resp.GetModels()[0]; m.GetId() != "swift" || !m.GetIsDefault() || !slices.Equal(m.GetSupportedEfforts(), []string{"low", "high"}) {
		t.Errorf("model = %v", m)
	}
}

func TestCheckLogin(t *testing.T) {
	for behaviour, want := range map[string]bossanovav1.AgentLoginStatus{
		"signed-in":  bossanovav1.AgentLoginStatus_AGENT_LOGIN_STATUS_LOGGED_IN,
		"signed-out": bossanovav1.AgentLoginStatus_AGENT_LOGIN_STATUS_LOGGED_OUT,
	} {
		resp, err := newTestServer(t, behaviour).CheckLogin(t.Context(), &bossanovav1.CheckLoginRequest{})
		if err != nil || resp.GetStatus() != want {
			t.Errorf("%s: status = %v, %v", behaviour, resp.GetStatus(), err)
		}
	}
}

func TestUntrustedProjectIsRefused_Chat_AC540503(t *testing.T) {
	s := newTestServer(t, "signed-in")
	_, err := s.BuildInteractiveCommand(t.Context(), &bossanovav1.BuildInteractiveCommandRequest{
		SessionId: chatID, ProjectTrust: bossanovav1.ProjectTrustDecision_PROJECT_TRUST_DECISION_DENY,
	})
	if status.Code(err) != codes.FailedPrecondition {
		t.Errorf("err = %v", err)
	}
}
