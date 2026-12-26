package chatpicker

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/recurser/bossalib/archiverefusal"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// refusingArchive refuses an archive sent without consent.
type refusingArchive struct {
	chatPickerStub
	refusal error
}

func (s *refusingArchive) ArchiveSession(ctx context.Context, req *pb.ArchiveSessionRequest) (*pb.ArchiveSessionResponse, error) {
	resp, err := s.chatPickerStub.ArchiveSession(ctx, req)
	if err == nil && !req.GetShouldDiscardFiles() {
		return nil, s.refusal
	}
	return resp, err
}

// A refused archive asks once more at 80 columns, and only "y" consents: enter,
// n and esc keep the session.
func TestChatPickerAsksBeforeDeletingFiles_Sessions_AC309007(t *testing.T) {
	const warning = "Archiving would permanently delete files that are not in git, including docs/a-rather-long-folder-name/notes.md."
	refusal := archiverefusal.NewError(pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_LOCAL_FILES,
		"docs/a-rather-long-folder-name/notes.md", errors.New("held"))

	keys := map[string]tea.KeyPressMsg{
		"y":     {Code: 'y', Text: "y"},
		"enter": {Code: tea.KeyEnter},
		"n":     {Code: 'n', Text: "n"},
		"esc":   {Code: tea.KeyEscape},
	}
	for name, key := range keys {
		for _, listFailed := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				stub := &refusingArchive{chatPickerStub: chatPickerStub{archiveResp: &pb.ArchiveSessionResponse{}}, refusal: refusal}
				m := newTestModel(stub, context.Background(), "session-1", "")
				m.width, m.height, m.loading = 80, 30, false
				if listFailed {
					m.err = errors.New("list failed")
				}
				update := func(msg tea.Msg) tea.Cmd {
					next, cmd := m.Update(msg)
					m = next.(Model)
					return cmd
				}

				update(tea.KeyPressMsg{Code: 'a', Text: "a"})
				update(update(keys["y"])())
				if m.archived || m.confirm != confirmDiscardFiles || m.statusMsg != "" {
					t.Fatalf("archived=%v confirm=%v status=%q, want the second question", m.archived, m.confirm, m.statusMsg)
				}
				view := ansi.Strip(m.View().Content)
				if got := strings.Join(strings.Fields(view), " "); !strings.Contains(got, warning) ||
					!strings.Contains(got, "[y] archive anyway [enter/n] keep session") {
					t.Fatalf("view = %q", view)
				}
				for _, line := range strings.Split(view, "\n") {
					if width := ansi.StringWidth(strings.TrimRight(line, " ")); width > 80 && strings.Contains(line, "Archiving") {
						t.Fatalf("line is %d columns: %q", width, line)
					}
				}

				cmd := update(key)
				if m.confirm != confirmNone {
					t.Fatalf("confirm = %v after %s", m.confirm, name)
				}
				if name != "y" {
					if m.archiving || stub.lastArchiveReq.GetShouldDiscardFiles() {
						t.Fatalf("%s archived the session", name)
					}
					return
				}
				update(cmd())
				if !m.archived || !stub.lastArchiveReq.GetShouldDiscardFiles() {
					t.Fatalf("archived=%v request=%v, want a consented archive", m.archived, stub.lastArchiveReq)
				}
			})
		}
	}
}
