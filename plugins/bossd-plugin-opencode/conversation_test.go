package main

import (
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// recordedConversation is a session as opencode 1.19.6 wrote it, its paths
// shortened.
var recordedConversation = []struct{ message, part string }{
	{`{"role":"user","summary":{"diffs":[]}}`, `{"type":"text","text":"<system-reminder>\nboss context\n</system-reminder>\n\nFix the cart"}`},
	{`{"role":"user","summary":{"diffs":[]}}`, `{"type":"text","synthetic":true,"text":"Called the Read tool"}`},
	{`{"role":"assistant"}`, `{"type":"step-start","snapshot":"ceb9"}`},
	{`{"role":"assistant"}`, `{"type":"tool","tool":"read","state":{"status":"completed","input":{"filePath":"/work/a.txt"},"output":"1: one","metadata":{"truncated":false},"title":"a.txt"}}`},
	{`{"role":"assistant"}`, `{"type":"tool","tool":"bash","state":{"status":"completed","input":{"command":"go test ./cart"},"output":"FAIL","metadata":{"output":"FAIL","exit":3}}}`},
	{`{"role":"assistant"}`, `{"type":"tool","tool":"edit","state":{"status":"completed","input":{"filePath":"/work/a.txt","oldString":"two","newString":"three\nfour"},"metadata":{"filediff":{"additions":2,"deletions":1}}}}`},
	{`{"role":"assistant"}`, `{"type":"patch","hash":"6218","files":["/work/a.txt"]}`},
	{`{"role":"assistant"}`, `{"type":"tool","tool":"write","state":{"status":"completed","input":{"filePath":"/work/b.txt","content":"x\ny\n"},"metadata":{"exists":false}}}`},
	{`{"role":"assistant"}`, `{"type":"tool","tool":"grep","state":{"status":"completed","input":{"pattern":"three"},"metadata":{"matches":1}}}`},
	{`{"role":"assistant"}`, `{"type":"tool","tool":"read","state":{"status":"error","input":{"filePath":"/work/none.txt"},"error":"File not found"}}`},
	{`{"role":"assistant"}`, `{"type":"text","text":"The cart adds up."}`},
	{`{"role":"assistant"}`, `{"type":"tool","tool":"question","state":{"status":"running","input":{"questions":[{"question":"Which code wins?","options":[{"label":"The older"},{"label":"The newer"}]}]}}}`},
}

func recordedServer(t *testing.T) *Server {
	t.Helper()
	path := filepath.Join(t.TempDir(), "opencode.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	run := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	run(`CREATE TABLE session (id text PRIMARY KEY)`)
	run(`CREATE TABLE message (id text PRIMARY KEY, session_id text, time_created integer, time_updated integer, data text)`)
	run(`CREATE TABLE part (id text PRIMARY KEY, message_id text, session_id text, time_created integer, time_updated integer, data text)`)
	run(`INSERT INTO session VALUES ('ses_1')`)
	for i, r := range recordedConversation {
		id := "msg_1"
		if strings.Contains(r.message, "assistant") {
			id = "msg_2"
		}
		run(`INSERT OR IGNORE INTO message VALUES (?, 'ses_1', ?, ?, ?)`, id, 1000+i, 1000+i, r.message)
		run(`INSERT INTO part VALUES (?, ?, 'ses_1', ?, ?, ?)`, "prt_"+string(rune('a'+i)), id, 1000+i, 1000+i, r.part)
	}
	s := newServer(nil, zerolog.Nop())
	s.store = &opencodeStore{cachedPath: path}
	return s
}

func TestReadTranscript_ShowsARecordedConversation_Chat_AC560701(t *testing.T) {
	s := recordedServer(t)
	req := &bossanovav1.ReadTranscriptRequest{WorkDir: "/work", AgentSessionId: "ses_1", ShouldIncludeActivity: true}
	resp, err := s.ReadTranscript(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range resp.GetMessages() {
		line := m.GetRole() + " " + m.GetKind() + ": " + m.GetText()
		if m.GetStep().GetIsError() {
			line += " (failed)"
		}
		if r := m.GetStep().GetResult(); r != "" {
			line += " = " + r
		}
		got = append(got, line)
	}
	want := []string{
		"user text: Fix the cart",
		"assistant step: Read a.txt",
		"assistant step: Ran go test ./cart (failed) = exit 3",
		"assistant step: Edited a.txt = +2 −1",
		"assistant step: Wrote b.txt = +2",
		"assistant step: Searched three = 1 match",
		"assistant step: Read none.txt (failed)",
		"assistant text: The cart adds up.",
		"assistant question: Which code wins?",
	}
	if !slices.Equal(got, want) {
		t.Errorf("messages =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !resp.GetExists() || resp.GetFinalAssistantText() != "The cart adds up." || resp.GetRevision() == "" {
		t.Errorf("exists %v, final %q, revision %q", resp.GetExists(), resp.GetFinalAssistantText(), resp.GetRevision())
	}

	// Asked again with nothing new, it answers with the revision alone.
	req.KnownRevision = resp.GetRevision()
	if again, err := s.ReadTranscript(t.Context(), req); err != nil || len(again.GetMessages()) != 0 || again.GetRevision() != req.GetKnownRevision() {
		t.Errorf("an unchanged conversation was read again: %v, %v", again, err)
	}
}
