package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/ui"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// [u] in a session's chat list opens that session's deleted chats; restoring
// one returns to the chat list with the restored chat highlighted.
func TestChatPickerUndelete_Sessions_AC289102_OpensTheSessionsTrashAndRestoreReturns(t *testing.T) {
	client := &stubClient{}
	client.trashedChats = []*pb.AgentChat{{SessionId: "sess-1", AgentSessionId: "bin", Title: "Old idea"}}
	a := NewApp(client, nil)
	a.width, a.height = 120, 40
	a.chatPicker = a.newChatPickerModel("sess-1", "")
	a.activeView = ui.ViewChatPicker

	model, cmd := a.Update(keyPress('u'))
	a = model.(App)
	if cmd == nil {
		t.Fatal("[u] returned no command")
	}
	switchMsg, ok := cmd().(ui.SwitchViewMsg)
	if !ok || switchMsg.View != ui.ViewChatTrash || switchMsg.SessionID != "sess-1" {
		t.Fatalf("[u] target = %#v, want the chat trash of sess-1", switchMsg)
	}
	model, _ = a.Update(switchMsg)
	a = model.(App)
	if a.activeView != ui.ViewChatTrash || a.chatTrash.SessionID() != "sess-1" {
		t.Fatalf("active view = %v for session %q, want the chat trash of sess-1", a.activeView, a.chatTrash.SessionID())
	}
	model, _ = a.Update(a.chatTrash.Init()().(tea.BatchMsg)[1]())
	a = model.(App)

	model, cmd = a.Update(keyPress('r'))
	a = model.(App)
	if cmd == nil {
		t.Fatal("[r] returned no command")
	}
	model, _ = a.Update(cmd())
	a = model.(App)
	if len(client.restoreCalls) != 1 || client.restoreCalls[0] != "sess-1/bin" {
		t.Fatalf("restores = %v, want sess-1/bin", client.restoreCalls)
	}
	if a.activeView != ui.ViewChatPicker || a.chatPicker.SessionID() != "sess-1" {
		t.Fatalf("after restore active view = %v, want the chat picker of sess-1", a.activeView)
	}
}
