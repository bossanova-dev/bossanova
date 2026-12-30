package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestTranscriptSaysWhenACodexChatFirstNamedAPullRequest(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	s := newTestServer(t)
	const address = "https://github.com/acme/app/pull/12"
	opened := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	const id = "019e068c-0000-7000-8000-00000000000b"
	path := shardedRolloutPath(filepath.Join(home, codexSessionsDir), id)
	copyFixture(t, "testdata/transcripts/sample.jsonl", path)
	rollout, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rollout = append(rollout, `{"timestamp":"2026-12-29T09:00:00Z","type":"response_item","payload":{"type":"function_call_output","output":"`+address+`\n"}}`+"\n"...)
	if err := os.WriteFile(path, rollout, 0o600); err != nil {
		t.Fatal(err)
	}

	resp, err := s.TranscriptExists(t.Context(), &bossanovav1.TranscriptExistsRequest{
		WorkDir: sampleRolloutCWD, AgentSessionId: id, Mention: address,
		MentionSinceAt: timestamppb.New(opened.Add(-time.Minute)), MentionUntilAt: timestamppb.New(opened.Add(time.Hour)),
	})
	if err != nil || !resp.GetExists() || !resp.GetMentionedAt().AsTime().Equal(opened) {
		t.Fatalf("TranscriptExists = %v, %v; want the address first named at %v", resp, err, opened)
	}
}
