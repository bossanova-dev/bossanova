package main

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

const captureWorkDir = "/home/user/.cache/boss-grok/work"

var planPathRe = regexp.MustCompile(`/home/user/[^" ]*/plan\.md`)

// readCapture reads a real transcript with its steps, one short line each.
func readCapture(t *testing.T, transcript string) (*bossanovav1.ReadTranscriptResponse, []string) {
	t.Helper()
	s, home := newTestServer(t)
	dir := installSession(t, home, sessionA, transcript)
	// Grok names its plan file by the session's own folder.
	writeFile(t, filepath.Join(dir, transcriptFile), planPathRe.ReplaceAllLiteralString(transcript, filepath.Join(dir, planFile)))
	resp, err := s.ReadTranscript(t.Context(), &bossanovav1.ReadTranscriptRequest{
		WorkDir: captureWorkDir, AgentSessionId: sessionA, ShouldIncludeActivity: true,
	})
	if err != nil || !resp.GetExists() {
		t.Fatalf("read transcript: exists=%v err=%v", resp.GetExists(), err)
	}
	var lines []string
	for _, m := range resp.GetMessages() {
		line := fmt.Sprintf("%s/%s %s", m.GetRole(), m.GetKind(), m.GetText())
		if step := m.GetStep(); step != nil {
			line += fmt.Sprintf(" [%s] error=%v", step.GetResult(), step.GetIsError())
		}
		lines = append(lines, line)
	}
	return resp, lines
}

func capture(t *testing.T, name string) string {
	t.Helper()
	return string(readTestdata(t, "transcripts/"+name+".jsonl"))
}

func TestReadTranscriptSteps(t *testing.T) {
	tests := []struct {
		capture string
		want    []string
	}{
		{"write", []string{"assistant/step Wrote new.txt [+2] error=false"}},
		{"failed-command", []string{"assistant/step Ran make -n foo [exit 2] error=false"}},
		{"rejected-edit", []string{"assistant/step Edited e.txt [rejected] error=true"}},
		{"questions", []string{"assistant/step Asked Which colour? [] error=false"}},
		{"plan", []string{"assistant/step Started a plan [] error=false", "assistant/step Wrote plan.md [+4] error=false", "assistant/step Proposed a plan [] error=false"}},
	}
	for _, tt := range tests {
		t.Run(tt.capture, func(t *testing.T) {
			_, lines := readCapture(t, capture(t, tt.capture))
			var steps []string
			for _, line := range lines {
				if strings.HasPrefix(line, "assistant/step") {
					steps = append(steps, line)
				}
			}
			if strings.Join(steps, "\n") != strings.Join(tt.want, "\n") {
				t.Errorf("steps =\n%s\nwant\n%s", strings.Join(steps, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
}

// A finished background job wakes grok with a notice written as a user turn.
func TestReadTranscriptHidesGroksOwnUserTurns(t *testing.T) {
	resp, lines := readCapture(t, capture(t, "background-job"))
	users := 0
	for _, line := range lines {
		if strings.HasPrefix(line, "user/") {
			users++
		}
	}
	if users != 1 || resp.GetFinalAssistantText() != "Done: hello from the scripted model" {
		t.Fatalf("final = %q, messages =\n%s\nwant one user message", resp.GetFinalAssistantText(), strings.Join(lines, "\n"))
	}
}

// The transcript names the pending question the way the terminal does, so
// bossd shows it once and an answer from either finds it.
func TestPendingQuestionMatchesPane(t *testing.T) {
	head, _, ok := strings.Cut(capture(t, "questions"), `"sessionUpdate":"tool_call_update"`)
	if !ok {
		t.Fatal("capture has no tool result")
	}
	head = head[:strings.LastIndex(head, "\n")+1]
	resp, _ := readCapture(t, head)
	last := resp.GetMessages()[len(resp.GetMessages())-1]
	if last.GetKind() != "question" || last.GetQuestion().GetId() != readMenu(t, "question-first-of-two").GetId() {
		t.Fatalf("last message = %v; want the question on screen", last)
	}
}

func TestReadTranscriptShowsPlanBeforeItsApproval(t *testing.T) {
	s, home := newTestServer(t)
	dir := installSession(t, home, sessionA, capture(t, "plan"))
	writeFile(t, filepath.Join(dir, planFile), "# Ship the widget\n")
	resp, err := s.ReadTranscript(t.Context(), &bossanovav1.ReadTranscriptRequest{AgentSessionId: sessionA, ShouldIncludeActivity: true})
	if err != nil {
		t.Fatal(err)
	}
	for i, m := range resp.GetMessages() {
		if m.GetText() == "Proposed a plan" {
			if got := resp.GetMessages()[i-1].GetText(); got != "# Ship the widget" {
				t.Fatalf("message before the proposal = %q; want the plan", got)
			}
			return
		}
	}
	t.Fatal("no proposal step")
}

func TestReadTranscriptReportsTurnError(t *testing.T) {
	resp, _ := readCapture(t, capture(t, "usage-limit"))
	if !strings.Contains(resp.GetLastTurnErrorMessage(), "You have reached your usage limit") {
		t.Errorf("error = %q; want the limit", resp.GetLastTurnErrorMessage())
	}
	stopped, _ := readCapture(t, capture(t, "rejected-edit"))
	if stopped.GetLastTurnErrorMessage() != "" {
		t.Errorf("a turn the user stopped reports error %q", stopped.GetLastTurnErrorMessage())
	}
}

// bossd matches a message it sent against the time it sent it.
func TestUserMessageKeepsSubsecondTime(t *testing.T) {
	s, home := newTestServer(t)
	installSession(t, home, sessionA, capture(t, "questions"))
	resp, err := s.ReadTranscript(t.Context(), &bossanovav1.ReadTranscriptRequest{AgentSessionId: sessionA})
	if err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339Nano, resp.GetMessages()[0].GetTimestamp())
	if err != nil || at.Nanosecond() == 0 {
		t.Fatalf("timestamp %q: %v; want fractions of a second", resp.GetMessages()[0].GetTimestamp(), err)
	}
	if last := resp.GetMessages()[len(resp.GetMessages())-1]; len(resp.GetMessages()) != 2 || last.GetRole() != "assistant" {
		t.Errorf("messages = %v; want only what was said", resp.GetMessages())
	}
}

func TestProgressAndLastTurn(t *testing.T) {
	full := strings.SplitAfter(strings.TrimSuffix(capture(t, "failed-command"), "\n"), "\n")
	tests := []struct {
		name    string
		records int
		isUser  bool
		phase   bossanovav1.AgentProgressPhase
	}{
		{"the user spoke", 1, true, bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL},
		{"a tool runs", 3, false, bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_EXECUTING_TOOL},
		{"the tool returned", 4, false, bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL},
		{"the turn ended", 6, false, bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_IDLE},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, home := newTestServer(t)
			installSession(t, home, sessionA, strings.Join(full[:tt.records], ""))
			last, _ := s.LastTurnIsUser(t.Context(), &bossanovav1.LastTurnIsUserRequest{AgentSessionId: sessionA})
			live, _ := s.ProbeProgressLiveness(t.Context(), &bossanovav1.ProbeProgressLivenessRequest{AgentSessionId: sessionA})
			if last.GetIsUser() != tt.isUser || !live.GetIsKnown() || live.GetPhase() != tt.phase {
				t.Errorf("is_user=%v known=%v phase=%v; want %v, %v", last.GetIsUser(), live.GetIsKnown(), live.GetPhase(), tt.isUser, tt.phase)
			}
		})
	}
}

func TestTallyAgentRunUsage(t *testing.T) {
	s, home := newTestServer(t)
	installSession(t, home, sessionA, capture(t, "background-job"))
	resp, err := s.TallyAgentRunUsage(t.Context(), &bossanovav1.TallyAgentRunUsageRequest{AgentSessionId: sessionA})
	if err != nil {
		t.Fatal(err)
	}
	// Two turns: two model calls with one tool call, then one.
	if !resp.GetIsKnown() || resp.GetModelCallCount() != 3 || resp.GetToolCallCount() != 1 || resp.GetOutputTokenCount() != 60 || resp.GetLastOutputAt() == nil {
		t.Errorf("usage = %v", resp)
	}
}

func TestGetChatTitle(t *testing.T) {
	s, home := newTestServer(t)
	dir := installSession(t, home, sessionA, capture(t, "write"))
	title := func() *bossanovav1.GetChatTitleResponse {
		resp, err := s.GetChatTitle(t.Context(), &bossanovav1.GetChatTitleRequest{SessionId: sessionA})
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	if got := title().GetTitle(); !strings.HasPrefix(got, "WRITE[") {
		t.Errorf("title = %q; want the first message until grok names the chat", got)
	}
	writeFile(t, filepath.Join(dir, summaryFile), `{"generated_title":"Add a file"}`)
	if got := title(); got.GetTitle() != "Add a file" || got.GetExplicit() {
		t.Errorf("title = %v; want grok's own", got)
	}
	writeFile(t, filepath.Join(dir, summaryFile), `{"generated_title":"My name","title_is_manual":true}`)
	if got := title(); got.GetTitle() != "My name" || !got.GetExplicit() {
		t.Errorf("title = %v; want an explicit rename", got)
	}
}
