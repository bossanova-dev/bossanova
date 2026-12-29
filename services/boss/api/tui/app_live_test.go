package tui

import (
	"context"
	"testing"

	tea "charm.land/bubbletea/v2"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"

	"github.com/recurser/boss/internal/domain/rpc"
)

type liveClient struct {
	*stubClient
	changes []*pb.WatchSessionsResponse
}

func (c *liveClient) WatchSessions(context.Context) (rpc.WatchSessionsStream, error) {
	return &liveStream{changes: c.changes}, nil
}

type liveStream struct {
	changes []*pb.WatchSessionsResponse
	read    int
}

func (s *liveStream) Receive() bool                  { s.read++; return s.read <= len(s.changes) }
func (s *liveStream) Msg() *pb.WatchSessionsResponse { return s.changes[s.read-1] }
func (s *liveStream) Err() error                     { return nil }
func (s *liveStream) Close() error                   { return nil }

func TestApp_FollowsTheDaemonsChangesUntilTheyEnd_Sessions_AC558202(t *testing.T) {
	client := &liveClient{stubClient: &stubClient{}, changes: []*pb.WatchSessionsResponse{{}}}
	a := NewApp(client, nil)
	step := func(msg tea.Msg) tea.Cmd {
		model, cmd := a.Update(msg)
		a = model.(App)
		return cmd
	}

	opened := a.openLiveCmd()()
	cmds, ok := step(opened)().(tea.BatchMsg)
	if !ok || !a.home.Live.On {
		t.Fatalf("after the watch opened: live %v, commands %v", a.home.Live.On, cmds)
	}
	if picker := a.newChatPickerModel("s-1", ""); !picker.Live.On || !a.newHomeModel().Live.On {
		t.Fatal("a view opened later follows the changes too")
	}

	ended := cmds[len(cmds)-1]()
	if _, ok := ended.(liveEndedMsg); !ok {
		t.Fatalf("after the last change: %T, want the end of the watch", ended)
	}
	if step(ended) == nil || a.home.Live.On {
		t.Fatal("once the watch ends, the board is back on its timer and the watch is opened again")
	}
}
