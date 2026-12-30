package main

import (
	"fmt"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestTranscriptSaysWhenAGrokChatFirstNamedAPullRequest(t *testing.T) {
	s, home := newTestServer(t)
	const address = "https://github.com/acme/app/pull/12"
	opened := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	const id = "01a2b575-4e33-78b1-af48-0b0bc1e2c01f"
	installSession(t, home, id, fmt.Sprintf(`{"timestamp_us":%d,"method":"session/update","params":{"update":{"sessionUpdate":"tool_call_update","rawOutput":{"output_for_prompt":"%s"}}}}`+"\n", opened.UnixMicro(), address))

	resp, err := s.TranscriptExists(t.Context(), &bossanovav1.TranscriptExistsRequest{
		AgentSessionId: id, Mention: address,
		MentionSinceAt: timestamppb.New(opened.Add(-time.Minute)), MentionUntilAt: timestamppb.New(opened.Add(time.Hour)),
	})
	if err != nil || !resp.GetExists() || !resp.GetMentionedAt().AsTime().Equal(opened) {
		t.Fatalf("TranscriptExists = %v, %v; want the address first named at %v", resp, err, opened)
	}
}
