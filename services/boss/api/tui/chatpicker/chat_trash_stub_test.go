package chatpicker

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// The picker counts the session's deleted chats; the stub's trash is empty.
func (s *chatPickerStub) ListTrashedChats(context.Context, string) ([]*pb.AgentChat, error) {
	return nil, nil
}

func (s *chatPickerStub) RestoreChat(context.Context, string, string) (*pb.AgentChat, error) {
	panic("unused")
}

// trashlessStub is a daemon built before the chat trash: it cannot list one.
type trashlessStub struct{ *chatPickerStub }

func (trashlessStub) ListTrashedChats(context.Context, string) ([]*pb.AgentChat, error) {
	return nil, errors.New("unimplemented")
}

// The delete confirmation promises a restore only once the daemon has answered
// a trash read; a daemon without a trash deletes for good.
func TestChatPickerDeletePromisesRestoreOnlyOnADaemonWithATrash(t *testing.T) {
	tests := []struct {
		name    string
		client  Client
		promise bool
	}{
		{"daemon with a trash", &chatPickerStub{}, true},
		{"daemon without a trash", trashlessStub{&chatPickerStub{}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := seedChatPicker(tt.client, "")
			updated, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
			m = updated.(Model)
			if msg := m.fetchTrashedChats()(); msg != nil {
				updated, _ = m.Update(msg)
				m = updated.(Model)
			}
			updated, _ = m.Update(keyPress('d'))
			m = updated.(Model)
			screen := ansi.Strip(m.View().Content)
			if !strings.Contains(screen, `Delete "Test chat"?`) {
				t.Fatalf("no delete confirmation on screen:\n%s", screen)
			}
			if got := strings.Contains(screen, "[u]ndelete restores it"); got != tt.promise {
				t.Fatalf("restore promise shown = %v, want %v:\n%s", got, tt.promise, screen)
			}
		})
	}
}
