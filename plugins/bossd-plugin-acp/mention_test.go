package main

import (
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"

	"github.com/recurser/bossd-plugin-acp/internal/state"
)

func TestTranscriptSaysWhenAnACPChatFirstNamedAPullRequest(t *testing.T) {
	const address = "https://github.com/acme/app/pull/12"
	opened := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	at := func(second int) time.Time { return opened.Add(time.Duration(second) * time.Second) }
	for name, records := range map[string][]state.Record{
		"a reply that arrives in pieces": {
			{At: at(-2), Kind: state.RecordReply, Message: "m1", Text: "Not " + address},
			{At: at(-2), Kind: state.RecordReply, Message: "m1", Text: "3 but"},
			{At: at(0), Kind: state.RecordReply, Message: "m2", Text: "Opened https://github.com/acme/"},
			{At: at(1), Kind: state.RecordReply, Message: "m2", Text: "app/pull/12."},
		},
		"what a command printed": {
			{At: at(0), Kind: state.RecordStep, Step: &state.Step{ID: "1", Verb: "Ran", Object: "gh pr create", Links: address}},
			{At: at(1), Kind: state.RecordReply, Message: "m1", Text: address},
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestServer(t, "signed-in")
			chat, _ := s.runner.dir.Chat(chatID)
			transcript, err := chat.OpenTranscript()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = transcript.Close() }()
			for _, r := range records {
				if err := transcript.Add(r); err != nil {
					t.Fatal(err)
				}
			}

			resp, err := s.TranscriptExists(t.Context(), &bossanovav1.TranscriptExistsRequest{
				AgentSessionId: chatID, Mention: address,
				MentionSinceAt: timestamppb.New(opened.Add(-time.Minute)), MentionUntilAt: timestamppb.New(opened.Add(time.Hour)),
			})
			if err != nil || !resp.GetExists() || !resp.GetMentionedAt().AsTime().Equal(opened) {
				t.Fatalf("TranscriptExists = %v, %v; want the address first named at %v", resp, err, opened)
			}
		})
	}
}
