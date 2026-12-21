package repos

// The Default subagent pool row: the pool a repo's new sessions run subagents
// on when they name no model, unless the session picks another. Empty means
// none: subagents stay on the main agent's pool. The choices are the vendor
// pools the local daemon has, listed the way the new-session wizard lists them
// (ui/poolchoice.go). Only a local daemon can list them, so the row is hidden
// until pools are known, and stays visible while the repo holds a value so it
// can still be read and cleared.

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/recurser/boss/api/tui/ui"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

const subagentPoolLabel = "Default subagent pool"

// repoSubagentPool is the row's state: the pools the daemon has, whether they
// were read at all, and the open picker.
type repoSubagentPool struct {
	pools  []agentcred.PoolSummary
	loaded bool
	open   bool
	table  ui.Table
}

type repoSettingsPoolsMsg struct {
	pools []agentcred.PoolSummary
	err   error
}

func (m RepoSettingsModel) loadSubagentPools() tea.Cmd {
	c, ok := m.client.(ui.PoolLister)
	if !ok {
		return nil
	}
	ctx := m.ctx
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		pools, err := ui.LoadPools(ctx, c)
		return repoSettingsPoolsMsg{pools: pools, err: err}
	}
}

// applyPoolsLoaded keeps the pools a successful read returned. A failed read
// leaves the pools unknown, which hides the row unless the repo holds a value.
func (m RepoSettingsModel) applyPoolsLoaded(msg repoSettingsPoolsMsg) RepoSettingsModel {
	if msg.err != nil {
		return m
	}
	m.subagentPool.pools = msg.pools
	m.subagentPool.loaded = true
	return m
}

func (m RepoSettingsModel) subagentPoolRowVisible() bool {
	return len(m.subagentPool.pools) > 0 || m.repo.GetDefaultSubagentPool() != ""
}

func (m RepoSettingsModel) subagentPoolOptions() []ui.PoolOption {
	return ui.RepoSubagentPoolOptions(m.subagentPool.pools)
}

func (m RepoSettingsModel) subagentPoolValue() string {
	current := m.repo.GetDefaultSubagentPool()
	if current == "" {
		return "None" + ui.StyleSubtle.Render(" · same as main agent")
	}
	value := ui.StyleEmphasis.Render(current)
	if m.subagentPool.loaded && !ui.PoolOptionOffered(m.subagentPoolOptions(), current) {
		value += ui.StyleStatusWarning.Render(" · no such pool")
	}
	return value
}

func (m RepoSettingsModel) renderSubagentPoolRow(cur rowID, keyWidth, rowWidth int) string {
	if !m.subagentPoolRowVisible() {
		return ""
	}
	return ui.RenderFieldRow(cur == repoSettingsRowSubagentPool, ui.KeyValueLine(subagentPoolLabel, m.subagentPoolValue(), keyWidth, rowWidth)) + "\n"
}

// poolPickerAvail is the columns the picker table can use inside the content
// inset the picker view gives it.
func (m RepoSettingsModel) poolPickerAvail() int { return max(m.width-4, 0) }

func (m RepoSettingsModel) openSubagentPoolPicker() RepoSettingsModel {
	opts := m.subagentPoolOptions()
	cursor := ui.PoolOptionIndex(opts, m.repo.GetDefaultSubagentPool())
	m.subagentPool.table = ui.PoolPickerTable(opts, cursor, m.poolPickerAvail())
	m.subagentPool.open = true
	return m
}

// updateSubagentPoolPicker drives the picker. Choosing the pool the repo
// already has writes nothing.
func (m RepoSettingsModel) updateSubagentPoolPicker(msg tea.KeyMsg) (RepoSettingsModel, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.subagentPool.open = false
		return m, nil
	case "enter", "space":
		m.subagentPool.open = false
		opts := m.subagentPoolOptions()
		idx := m.subagentPool.table.Cursor()
		if idx < 0 || idx >= len(opts) || opts[idx].Value == m.repo.GetDefaultSubagentPool() {
			return m, nil
		}
		pick := opts[idx].Value
		m.err = nil
		return m, m.saveSettings(&pb.UpdateRepoRequest{Id: m.repoID, DefaultSubagentPool: &pick})
	}
	var cmd tea.Cmd
	m.subagentPool.table, cmd = m.subagentPool.table.Update(msg)
	return m, cmd
}

func (m RepoSettingsModel) subagentPoolPickerContent() string {
	pad := lipgloss.NewStyle().Padding(0, 2)
	return ui.StyleTitle.Render(subagentPoolLabel) + "\n\n" +
		pad.Foreground(ui.ColorMuted).Render(ui.PoolRepoSubagentDescription) + "\n\n" +
		pad.Render(m.subagentPool.table.View()) + "\n" +
		ui.ActionBarWidth(m.width, []string{"[enter] select"}, []string{"[esc] back"})
}
