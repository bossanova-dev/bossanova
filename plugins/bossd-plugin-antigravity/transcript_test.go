package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/recurser/bossalib/contract/plugin/userturn"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestReadTranscript(t *testing.T) {
	s, home := newTestServer(t)
	installTranscript(t, home, conversationA, string(readTestdata(t, "transcripts/create-file.jsonl")))

	resp, err := s.ReadTranscript(context.Background(), &bossanovav1.ReadTranscriptRequest{AgentSessionId: conversationA})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.GetExists() || resp.GetFinalAssistantText() != "done" {
		t.Fatalf("exists=%v final=%q; want the transcript's last reply", resp.GetExists(), resp.GetFinalAssistantText())
	}
	msgs := resp.GetMessages()
	if len(msgs) != 2 || msgs[0].GetRole() != "user" || msgs[1].GetRole() != "assistant" {
		t.Fatalf("messages = %v; want the user request then the text reply, without tool steps", msgs)
	}
	wantUser := "Create a file named hello.txt in the current directory\ncontaining exactly the word hi, using your file writing tool.\nThen reply with the word done."
	if msgs[0].GetText() != wantUser {
		t.Fatalf("user text = %q; want the request without agy's metadata blocks", msgs[0].GetText())
	}
	if _, err := time.Parse(time.RFC3339Nano, msgs[0].GetTimestamp()); err != nil {
		t.Fatalf("user timestamp %q does not parse as RFC3339: %v", msgs[0].GetTimestamp(), err)
	}

	tail, err := s.ReadTranscript(context.Background(), &bossanovav1.ReadTranscriptRequest{AgentSessionId: conversationA, MaxMessages: 1})
	if err != nil || len(tail.GetMessages()) != 1 || tail.GetMessages()[0].GetText() != "done" {
		t.Fatalf("max_messages=1 gave %v, %v; want only the newest message", tail.GetMessages(), err)
	}
}

func TestWhatBossanovaTypesIsAnEvent_Chat_AC573101(t *testing.T) {
	steps := []transcriptStep{
		{Type: "USER_INPUT", Source: "USER_EXPLICIT", Content: "<USER_REQUEST>\n" + userturn.LimitEnded + "\n</USER_REQUEST>"},
		{Type: "USER_INPUT", Source: "USER_EXPLICIT", Content: "<USER_REQUEST>\nIs it live?\n</USER_REQUEST>"},
	}
	all, _ := transcriptMessages(steps, 0, true)
	if len(all) != 2 || all[0].GetKind() != "event" || all[0].GetEvent().GetText() == "" || all[1].GetRole() != "user" {
		t.Errorf("detailed read = %v, want an event and the person's question", all)
	}
	if said, _ := transcriptMessages(steps, 0, false); len(said) != 1 || said[0].GetText() != "Is it live?" {
		t.Errorf("plain read = %v, want the person's question alone", said)
	}
}

func TestTranscriptLookupsRejectForeignIDs(t *testing.T) {
	s, home := newTestServer(t)
	installTranscript(t, home, conversationB, string(readTestdata(t, "transcripts/create-file.jsonl")))
	for _, id := range []string{"", "../" + conversationB, strings.ToUpper(conversationB), conversationA} {
		exists, err := s.TranscriptExists(context.Background(), &bossanovav1.TranscriptExistsRequest{AgentSessionId: id})
		if err != nil || exists.GetExists() {
			t.Errorf("TranscriptExists(%q) = %v, %v; want false", id, exists.GetExists(), err)
		}
	}
	exists, _ := s.TranscriptExists(context.Background(), &bossanovav1.TranscriptExistsRequest{AgentSessionId: conversationB})
	if !exists.GetExists() {
		t.Fatal("installed transcript not found")
	}
}

func TestLastTurnIsUser(t *testing.T) {
	user := `{"type":"USER_INPUT","source":"USER_EXPLICIT","status":"DONE","created_at":"2026-11-20T10:00:00Z","content":"<USER_REQUEST>\nnext\n</USER_REQUEST>"}`
	system := `{"type":"SYSTEM_MESSAGE","source":"SYSTEM","status":"DONE","created_at":"2026-11-20T10:00:01Z","content":"notice"}`
	reply := string(readTestdata(t, "transcripts/resume.jsonl"))
	tests := []struct {
		name string
		body string
		want bool
	}{
		{"agent replied last", reply, false},
		{"user spoke last", reply + user + "\n", true},
		{"system notice after the user", reply + user + "\n" + system + "\n", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, home := newTestServer(t)
			installTranscript(t, home, conversationA, tt.body)
			resp, err := s.LastTurnIsUser(context.Background(), &bossanovav1.LastTurnIsUserRequest{AgentSessionId: conversationA})
			if err != nil || resp.GetIsUser() != tt.want {
				t.Fatalf("is_user = %v, %v; want %v", resp.GetIsUser(), err, tt.want)
			}
		})
	}
}

func testUserStep(t *testing.T, text string) string {
	t.Helper()
	line, err := json.Marshal(transcriptStep{
		Type:      "USER_INPUT",
		Source:    "USER_EXPLICIT",
		Status:    "DONE",
		CreatedAt: "2026-11-20T10:00:00Z",
		Content:   "<USER_REQUEST>\n" + text + "\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nlocal time\n</ADDITIONAL_METADATA>",
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(line)
}

func TestGetChatTitle(t *testing.T) {
	s, home := newTestServer(t)
	assistantStep := `{"type":"PLANNER_RESPONSE","source":"MODEL","status":"DONE","created_at":"2026-11-20T10:00:01Z","content":"Ready."}`
	contextTurn := "You are running inside a bossanova-managed chat.\n\n" + contextOnlyTurnNote

	installTranscript(t, home, conversationA, string(readTestdata(t, "transcripts/create-file.jsonl")))
	installTranscript(t, home, conversationB, string(readTestdata(t, "transcripts/resume.jsonl")))
	installTranscript(t, home, conversationC, strings.Join([]string{
		testUserStep(t, contextTurn),
		assistantStep,
		testUserStep(t, "Fix the login redirect\nwith a regression test"),
	}, "\n")+"\n")
	installTranscript(t, home, conversationD, strings.Join([]string{
		testUserStep(t, contextTurn),
		assistantStep,
	}, "\n")+"\n")
	installJSON(t, home, "conversation_metadata.json", map[string]any{"conversations": map[string]any{
		conversationB: map[string]any{"summary": map[string]any{"Title": "Echo a word back"}},
		conversationC: map[string]any{"summary": map[string]any{"Title": "Session context acknowledgement"}},
		conversationD: map[string]any{"summary": map[string]any{"Title": "Session context acknowledgement"}},
	}})

	fromRequest, _ := s.GetChatTitle(context.Background(), &bossanovav1.GetChatTitleRequest{SessionId: conversationA})
	if fromRequest.GetTitle() != "Create a file named hello.txt in the current directory" || fromRequest.GetExplicit() {
		t.Errorf("title = %q explicit=%v; want the first request line", fromRequest.GetTitle(), fromRequest.GetExplicit())
	}
	stored, _ := s.GetChatTitle(context.Background(), &bossanovav1.GetChatTitleRequest{SessionId: conversationB})
	if stored.GetTitle() != "Echo a word back" {
		t.Errorf("title = %q; want agy's stored title", stored.GetTitle())
	}
	afterContext, err := s.GetChatTitle(context.Background(), &bossanovav1.GetChatTitleRequest{SessionId: conversationC})
	if err != nil || afterContext.GetTitle() != "Fix the login redirect" || afterContext.GetExplicit() {
		t.Errorf("after context-only turn: title = %q explicit=%v err=%v; want first real request line", afterContext.GetTitle(), afterContext.GetExplicit(), err)
	}
	contextOnly, err := s.GetChatTitle(context.Background(), &bossanovav1.GetChatTitleRequest{SessionId: conversationD})
	if err != nil || contextOnly.GetTitle() != "" || contextOnly.GetExplicit() {
		t.Errorf("context-only transcript: title = %q explicit=%v err=%v; want empty title", contextOnly.GetTitle(), contextOnly.GetExplicit(), err)
	}
}

type failingTailReader struct {
	head      []byte
	tailReads int
}

func (r *failingTailReader) Read(p []byte) (int, error) {
	if len(r.head) > 0 {
		n := copy(p, r.head)
		r.head = r.head[n:]
		return n, nil
	}
	r.tailReads++
	return 0, errors.New("unexpected read past opening user request")
}

func TestReadOpeningUserRequestStopsBeforeTail(t *testing.T) {
	assistantStep := `{"type":"PLANNER_RESPONSE","source":"MODEL","status":"DONE","created_at":"2026-11-20T10:00:01Z","content":"Ready."}`
	contextTurn := "You are running inside a bossanova-managed chat.\n\n" + contextOnlyTurnNote

	tests := []struct {
		name            string
		head            string
		wantContextOnly bool
		wantFirstReal   string
	}{
		{
			name:            "normal opening turn stops on first user step",
			head:            testUserStep(t, "Fix the login redirect") + "\n",
			wantContextOnly: false,
			wantFirstReal:   "Fix the login redirect",
		},
		{
			name: "context-only opening turn stops on first real user step",
			head: strings.Join([]string{
				testUserStep(t, contextTurn),
				assistantStep,
				testUserStep(t, "Fix the login redirect"),
			}, "\n") + "\n",
			wantContextOnly: true,
			wantFirstReal:   "Fix the login redirect",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &failingTailReader{head: []byte(tt.head)}
			got, err := readOpeningUserRequest(r)
			if err != nil {
				t.Fatalf("readOpeningUserRequest() err = %v; want nil without reading tail", err)
			}
			if r.tailReads != 0 {
				t.Errorf("tailReads = %d; want 0", r.tailReads)
			}
			if got.contextOnly != tt.wantContextOnly || got.firstReal != tt.wantFirstReal {
				t.Errorf("got = %+v; want contextOnly=%v firstReal=%q", got, tt.wantContextOnly, tt.wantFirstReal)
			}
		})
	}
}

func TestProbeProgressLiveness(t *testing.T) {
	user := `{"type":"USER_INPUT","source":"USER_EXPLICIT","status":"DONE","created_at":"2026-11-20T10:00:00Z","content":"go"}`
	toolCall := `{"type":"PLANNER_RESPONSE","source":"MODEL","status":"DONE","created_at":"2026-11-20T10:00:05Z","tool_calls":[{"name":"run_command","args":{}}]}`
	toolResult := `{"type":"GENERIC","source":"MODEL","status":"DONE","created_at":"2026-11-20T10:00:06Z","content":"ok"}`
	reply := `{"type":"PLANNER_RESPONSE","source":"MODEL","status":"DONE","created_at":"2026-11-20T10:00:09Z","content":"finished"}`
	system := `{"type":"SYSTEM_MESSAGE","source":"SYSTEM","status":"DONE","created_at":"2026-11-20T10:00:10Z","content":"notice"}`
	at := func(s string) time.Time { v, _ := time.Parse(time.RFC3339, s); return v }
	tests := []struct {
		name          string
		lines         []string
		phase         bossanovav1.AgentProgressPhase
		assistantAt   time.Time
		wantProgressT time.Time
	}{
		{"waiting on the model", []string{user}, bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL, time.Time{}, at("2026-11-20T10:00:00Z")},
		{"running a tool", []string{user, toolCall}, bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_EXECUTING_TOOL, time.Time{}, at("2026-11-20T10:00:05Z")},
		{"tool returned", []string{user, toolCall, toolResult}, bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL, time.Time{}, at("2026-11-20T10:00:06Z")},
		{"turn finished, then a system notice", []string{user, toolCall, toolResult, reply, system}, bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_IDLE, at("2026-11-20T10:00:09Z"), at("2026-11-20T10:00:09Z")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, home := newTestServer(t)
			path := installTranscript(t, home, conversationA, strings.Join(tt.lines, "\n")+"\n")
			// An mtime in the past leaves the records' own times in charge.
			if err := os.Chtimes(path, at("2026-11-20T09:00:00Z"), at("2026-11-20T09:00:00Z")); err != nil {
				t.Fatal(err)
			}
			resp, err := s.ProbeProgressLiveness(context.Background(), &bossanovav1.ProbeProgressLivenessRequest{AgentSessionId: conversationA})
			if err != nil || !resp.GetIsKnown() || resp.GetPhase() != tt.phase {
				t.Fatalf("known=%v phase=%v err=%v; want %v", resp.GetIsKnown(), resp.GetPhase(), err, tt.phase)
			}
			if !resp.GetLastProgressAt().AsTime().Equal(tt.wantProgressT) {
				t.Errorf("last_progress_at = %v; want %v", resp.GetLastProgressAt().AsTime(), tt.wantProgressT)
			}
			if got := resp.GetLastAssistantMessageAt(); (got != nil) != !tt.assistantAt.IsZero() || (got != nil && !got.AsTime().Equal(tt.assistantAt)) {
				t.Errorf("last_assistant_message_at = %v; want %v", got, tt.assistantAt)
			}
		})
	}
}

// A long tool call writes its result step stamped with the tool's start time;
// the transcript's write time must carry progress forward.
func TestProbeProgressLivenessUsesWriteTimeAsFloor(t *testing.T) {
	s, home := newTestServer(t)
	path := installTranscript(t, home, conversationA,
		`{"type":"GENERIC","source":"MODEL","status":"DONE","created_at":"2026-11-20T10:00:06Z","content":"build ok"}`+"\n")
	written := time.Date(2026, 11, 20, 10, 15, 0, 0, time.UTC)
	if err := os.Chtimes(path, written, written); err != nil {
		t.Fatal(err)
	}
	resp, err := s.ProbeProgressLiveness(context.Background(), &bossanovav1.ProbeProgressLivenessRequest{AgentSessionId: conversationA})
	if err != nil || !resp.GetLastProgressAt().AsTime().Equal(written) {
		t.Fatalf("last_progress_at = %v, %v; want the write time %v", resp.GetLastProgressAt().AsTime(), err, written)
	}
}
