package chattrash

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type trashScreenClient struct {
	chats      []*pb.AgentChat
	restoreErr error
	restored   []string
}

func (f *trashScreenClient) ListTrashedChats(context.Context, string) ([]*pb.AgentChat, error) {
	return f.chats, nil
}

func (f *trashScreenClient) RestoreChat(_ context.Context, sessionID, agentSessionID string) (*pb.AgentChat, error) {
	f.restored = append(f.restored, sessionID+"/"+agentSessionID)
	return &pb.AgentChat{AgentSessionId: agentSessionID}, f.restoreErr
}

func key(s string) tea.KeyMsg {
	if s == "enter" {
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	}
	if s == "esc" {
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	}
	return tea.KeyPressMsg{Code: rune(s[0]), Text: s}
}

// loaded runs the screen's fetch and returns it sized and listing the chats.
func loaded(t *testing.T, c *trashScreenClient) Model {
	t.Helper()
	m := NewModel(c, context.Background(), "sess-1")
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = updated.(Model)
	updated, _ = m.Update(m.fetch()())
	return updated.(Model)
}

func trashedChat(id, title string) *pb.AgentChat {
	return &pb.AgentChat{AgentSessionId: id, Title: title, AgentName: "claude", TrashedAt: timestamppb.New(time.Now().Add(-time.Hour))}
}

func TestChatTrash_Sessions_AC289102_ListsDeletedChatsAndRestoresTheSelectedOne(t *testing.T) {
	c := &trashScreenClient{chats: []*pb.AgentChat{trashedChat("a", "First idea"), trashedChat("b", "Second idea")}}
	m := loaded(t, c)
	if view := m.View().Content; !strings.Contains(view, "First idea") || !strings.Contains(view, "Second idea") || !strings.Contains(view, "restore") {
		t.Fatalf("view = %q, want both chats and a restore action", view)
	}

	updated, _ := m.Update(key("down"))
	m = updated.(Model)
	updated, cmd := m.Update(key("r"))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("[r] returned no command")
	}
	updated, _ = m.Update(cmd())
	m = updated.(Model)

	if len(c.restored) != 1 || c.restored[0] != "sess-1/b" {
		t.Fatalf("restores = %v, want sess-1/b", c.restored)
	}
	if m.RestoredChatID() != "b" {
		t.Fatalf("RestoredChatID = %q, want b", m.RestoredChatID())
	}
}

func TestChatTrashKeepsTheScreenAndSaysWhyWhenRestoreFails(t *testing.T) {
	c := &trashScreenClient{chats: []*pb.AgentChat{trashedChat("a", "First idea")}, restoreErr: errors.New("daemon down")}
	m := loaded(t, c)
	updated, cmd := m.Update(key("enter"))
	m = updated.(Model)
	updated, _ = m.Update(cmd())
	m = updated.(Model)
	if m.RestoredChatID() != "" || m.Cancelled() {
		t.Fatalf("a failed restore left the screen (restored %q, cancelled %v)", m.RestoredChatID(), m.Cancelled())
	}
	if view := m.View().Content; !strings.Contains(view, "Restore failed") {
		t.Fatalf("view = %q, want the restore failure", view)
	}
}

func TestChatTrashSaysWhenTheTrashIsEmptyAndEscLeaves(t *testing.T) {
	m := loaded(t, &trashScreenClient{})
	if view := m.View().Content; !strings.Contains(view, "No deleted chats") {
		t.Fatalf("view = %q, want the empty-trash line", view)
	}
	updated, _ := m.Update(key("r"))
	if updated.(Model).RestoredChatID() != "" {
		t.Fatal("[r] on an empty trash restored something")
	}
	updated, _ = updated.Update(key("esc"))
	if !updated.(Model).Cancelled() {
		t.Fatal("esc did not leave the screen")
	}
}

// A screen reopened for another session ignores the earlier screen's slow
// results, so it never lists or restores the first session's chats.
func TestChatTrashIgnoresResultsForAnotherSession(t *testing.T) {
	earlier := NewModel(&trashScreenClient{chats: []*pb.AgentChat{trashedChat("a", "First session idea")}}, context.Background(), "sess-a")
	staleList, staleRestore := earlier.fetch()(), earlier.restore("a")()

	m := NewModel(&trashScreenClient{}, context.Background(), "sess-b")
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = updated.(Model)
	updated, _ = m.Update(staleList)
	m = updated.(Model)
	if !m.loading || len(m.chats) != 0 {
		t.Fatalf("loading = %v, chats = %v; want still loading with no chats", m.loading, m.chats)
	}
	updated, _ = m.Update(staleRestore)
	m = updated.(Model)
	if m.RestoredChatID() != "" {
		t.Fatalf("RestoredChatID = %q, want none", m.RestoredChatID())
	}
}
