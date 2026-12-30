package main

import (
	"database/sql"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestTranscriptSaysWhenAnOpencodeChatFirstNamedAPullRequest(t *testing.T) {
	s := recordedServer(t)
	const address = "https://github.com/acme/app/pull/12"
	opened := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	db, err := sql.Open("sqlite", s.store.cachedPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for id, part := range map[string]struct {
		at   time.Time
		text string
	}{
		"prt_longer": {opened.Add(-time.Second), address + "3"},
		"prt_named":  {opened, "Opened " + address},
		"prt_again":  {opened.Add(time.Second), address},
	} {
		if _, err := db.Exec(`INSERT INTO part VALUES (?, 'msg_2', 'ses_1', ?, ?, ?)`, id, part.at.UnixMilli(), part.at.UnixMilli(),
			`{"type":"text","text":"`+part.text+`"}`); err != nil {
			t.Fatal(err)
		}
	}

	resp, err := s.TranscriptExists(t.Context(), &bossanovav1.TranscriptExistsRequest{
		AgentSessionId: "ses_1", Mention: address,
		MentionSinceAt: timestamppb.New(opened.Add(-time.Minute)), MentionUntilAt: timestamppb.New(opened.Add(time.Hour)),
	})
	if err != nil || !resp.GetExists() || !resp.GetMentionedAt().AsTime().Equal(opened) {
		t.Fatalf("TranscriptExists = %v, %v; want the address first named at %v", resp, err, opened)
	}
}
