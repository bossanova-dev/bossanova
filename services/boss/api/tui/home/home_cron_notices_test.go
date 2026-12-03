package home

import (
	"context"
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
)

// taggedNoteClient answers ListNotes from notes keyed by the requested tag.
type taggedNoteClient struct {
	Client
	byTag map[string][]*pb.Note
}

func (c *taggedNoteClient) ListNotes(_ context.Context, req *pb.ListNotesRequest) ([]*pb.Note, error) {
	var out []*pb.Note
	for _, tag := range req.GetTags() {
		out = append(out, c.byTag[tag]...)
	}
	return out, nil
}

// TestHomeNoticeShowsFailingCron: the note bossd leaves when a cron keeps
// failing before a session starts reaches Home beside the ticket notices.
func TestHomeNoticeShowsFailingCron(t *testing.T) {
	cronNote := &pb.Note{Id: "c", RepoId: "r1", Tags: []string{"cron", models.NoteTagCronFailing},
		Body: "Cron bs-build failed 3 fires in a row before a session started.\n\nLast error: workspace routing discovery unauthorized (401)"}
	c := &taggedNoteClient{byTag: map[string][]*pb.Note{
		models.NoteTagCronFailing:    {cronNote},
		models.NoteTagTicketNotMoved: {ticketNote("t", "PR #1 merged, but its ticket T-1 could not be moved")},
	}}
	msg, ok := fetchTicketNotices(c, context.Background(), 7)().(ticketNoticesMsg)
	if !ok || msg.Err != nil {
		t.Fatalf("fetch = %#v", msg)
	}
	h := applyNotices(t, noticeHome(c), msg)
	line := h.ticketNoticeLine()
	if !strings.Contains(line, "Cron bs-build failed 3 fires in a row") || !strings.Contains(line, "PR #1 merged") {
		t.Fatalf("notice = %q, want both the cron and the ticket notice", line)
	}

	if got, want := ticketNoticeText([]*pb.Note{cronNote}), "Cron bs-build failed 3 fires in a row before a session started. [c]lear"; got != want {
		t.Fatalf("single cron notice = %q, want %q", got, want)
	}
	if got := ticketNoticeText([]*pb.Note{cronNote, cronNote}); !strings.HasPrefix(got, "2 crons keep failing before a session starts. [c]lear all") {
		t.Fatalf("several cron notices = %q", got)
	}
}
