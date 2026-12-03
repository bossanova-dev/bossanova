package report

import (
	"context"
	"errors"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func TestSectionsSelectionAndWirePreview(t *testing.T) {
	parts := []*pb.ReportContext{
		{BossVersion: "v1", Os: "test"},
		{CurrentSession: &pb.Session{Id: "private-session"}},
		{Sessions: []*pb.SessionSummary{{Title: "private-title"}}},
		{DaemonStatuses: map[string]string{"daemon": "private-status"}},
		{BossLogTail: "private-client-log"},
		{BossdLogTail: "private-daemon-log"},
		{RecentTurns: []*pb.AgentTurn{{}}},
	}
	for selected := range parts {
		t.Run(sectionTitles[selected], func(t *testing.T) {
			sections := make([]Section, len(parts))
			for i, part := range parts {
				sections[i] = newSection(sectionTitles[i], part, nil)
				sections[i].Included = i == selected
			}
			got := BuildContext(sections)
			if !proto.Equal(got, parts[selected]) {
				t.Fatalf("selection leaked or omitted fields: %v", got)
			}
			var preview pb.ReportContext
			if err := protojson.Unmarshal([]byte(sections[selected].Text), &preview); err != nil {
				t.Fatal(err)
			}
			if !proto.Equal(&preview, got) {
				t.Fatalf("preview differs from submitted section: %v", &preview)
			}
			wire, err := protojson.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			if string(wire) != sections[selected].Text {
				t.Fatalf("preview = %q, wire = %q", sections[selected].Text, wire)
			}
		})
	}
}

func TestSectionsDefaultsAndUnavailable(t *testing.T) {
	sections := CollectSections(context.Background(), &fakeReportClient{err: errors.New("offline")}, nil, nil)
	if len(sections) != 7 {
		t.Fatalf("got %d sections", len(sections))
	}
	for i, section := range sections {
		if section.Included != (i == 0) {
			t.Fatalf("section %q included=%v", section.Title, section.Included)
		}
	}
	if sections[2].Err == nil {
		t.Fatal("failed session collection is available")
	}
	sections[2].Included = true
	got := BuildContext(sections)
	if len(got.Sessions) != 0 || got.Os == "" {
		t.Fatalf("unavailable section affected identity-only report: %v", got)
	}
}

func TestSectionsSnapshotDoesNotChangeAfterPreview(t *testing.T) {
	current := &pb.Session{Id: "approved"}
	statuses := map[string]string{"daemon": "approved"}
	sections := CollectSections(context.Background(), &fakeReportClient{}, current, statuses)
	current.Id = "changed"
	statuses["daemon"] = "changed"
	for i := range sections {
		sections[i].Included = true
	}
	got := BuildContext(sections)
	if got.CurrentSession.Id != "approved" || got.DaemonStatuses["daemon"] != "approved" {
		t.Fatalf("report changed after preview: %v", got)
	}
}
