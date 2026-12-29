package chatpicker

import (
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/recurser/boss/api/tui/ui"
)

type tickMsg struct{}

func tickCmd() tea.Cmd { return tea.Tick(2*time.Second, func(time.Time) tea.Msg { return tickMsg{} }) }

func (m Model) handleSessionsChanged(msg ui.SessionsChangedMsg) (Model, tea.Cmd) {
	if len(msg.IDs) > 0 && !slices.Contains(msg.IDs, m.sessionID) {
		return m, nil
	}
	now := m.clock()
	due, wait := m.Live.Changed(!m.blurred, m.lastRefreshAt, now)
	if due {
		m.lastRefreshAt = now
		return m, m.refreshStatuses()
	}
	if wait == 0 {
		return m, nil
	}
	return m, tea.Tick(wait, func(time.Time) tea.Msg { return msg })
}
