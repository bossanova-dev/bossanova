package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/domain/rpc"
	"github.com/recurser/boss/internal/domain/rpcerr"
)

const (
	liveRetryInterval = 5 * time.Second
	// liveUnsupportedRetryInterval is for a daemon that cannot report changes.
	// It can be updated while the TUI stays open.
	liveUnsupportedRetryInterval = time.Minute
)

// SessionWatcher reports which sessions change.
type SessionWatcher interface {
	WatchSessions(ctx context.Context) (rpc.WatchSessionsStream, error)
}

// liveChangeMsg carries one response of the open watch.
type liveChangeMsg struct {
	stream rpc.WatchSessionsStream
	ids    []string
}

// liveEndedMsg says that the watch ended, or could not be opened.
type liveEndedMsg struct{ err error }

// liveRetryMsg opens the watch again.
type liveRetryMsg struct{}

func (a App) openLiveCmd() tea.Cmd {
	client, ctx := a.client, a.ctx
	return func() tea.Msg {
		stream, err := client.WatchSessions(ctx)
		if err != nil {
			return liveEndedMsg{err: err}
		}
		return nextLiveChange(stream)()
	}
}

func nextLiveChange(stream rpc.WatchSessionsStream) tea.Cmd {
	return func() tea.Msg {
		if stream.Receive() {
			return liveChangeMsg{stream: stream, ids: stream.Msg().GetSessionIds()}
		}
		err := stream.Err()
		_ = stream.Close()
		return liveEndedMsg{err: err}
	}
}

// handleLiveChange passes a change to the view on screen, which decides when to
// read it. The first response names nothing, so the view then reads what changed
// before the watch was open.
func (a App) handleLiveChange(msg liveChangeMsg) (App, tea.Cmd) {
	a.setLive(true)
	next, cmd := a.delegateToActiveView(ui.SessionsChangedMsg{IDs: msg.ids})
	if app, ok := next.(App); ok {
		a = app
	}
	return a, tea.Batch(cmd, nextLiveChange(msg.stream))
}

// handleLiveEnded puts the views back on their timers until the watch is open again.
func (a App) handleLiveEnded(msg liveEndedMsg) (App, tea.Cmd) {
	a.setLive(false)
	wait := liveRetryInterval
	if rpcerr.KindOf(msg.err) == rpcerr.Unimplemented {
		wait = liveUnsupportedRetryInterval
	}
	return a, tea.Tick(wait, func(time.Time) tea.Msg { return liveRetryMsg{} })
}

func (a *App) setLive(isLive bool) {
	a.isLive = isLive
	a.home.Live.On = isLive
	a.chatPicker.Live.On = isLive
}
