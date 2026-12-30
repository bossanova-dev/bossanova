package main

import (
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestTranscriptSaysWhenAnAntigravityChatFirstNamedAPullRequest(t *testing.T) {
	s, home := newTestServer(t)
	const address = "https://github.com/acme/app/pull/12"
	opened := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	installTranscript(t, home, conversationB, `{"type":"RUN_COMMAND","source":"MODEL","status":"DONE","created_at":"2026-12-29T09:00:00Z","content":"`+address+`"}`+"\n")

	resp, err := s.TranscriptExists(t.Context(), &bossanovav1.TranscriptExistsRequest{
		AgentSessionId: conversationB, Mention: address,
		MentionSinceAt: timestamppb.New(opened.Add(-time.Minute)), MentionUntilAt: timestamppb.New(opened.Add(time.Hour)),
	})
	if err != nil || !resp.GetExists() || !resp.GetMentionedAt().AsTime().Equal(opened) {
		t.Fatalf("TranscriptExists = %v, %v; want the address first named at %v", resp, err, opened)
	}
}
