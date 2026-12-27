package newsession

// Pool choice for the new-session wizard: which pool the main agent of a Claude
// session runs on, and which pool its subagents that name no model run on. The
// options and their table come from ui/poolchoice.go, shared with the chat
// picker's new chat.
//
// Both steps appear together, only for a Claude session on a daemon that has at
// least one third-party (vendor) pool, and only when no explicit `--account`
// was given: an explicit account already names the main agent's pool, and the
// daemon refuses `pool` alongside `account_id`. A Codex or Antigravity session
// gets the subagent step alone, labelled as the place its Claude subagents run:
// the agent itself runs on its own account, so it has no main-agent pool.
// Anything else keeps today's behaviour and the request carries neither field.
// The default of each step sends nothing. In a repo with a default subagent pool
// the subagent step's default is that pool, and "Same as main agent" is an
// explicit choice that sends an empty value to override it.

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/recurser/boss/api/tui/ui"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// poolsMsg carries the vendor pools the daemon has, or none when the daemon
// cannot take a pool choice or the list could not be read. A failed fetch is
// not fatal: the wizard then offers no pool step, which is today's behaviour.
type poolsMsg struct {
	pools []agentcred.PoolSummary
	err   error
}

func fetchPools(c Client, ctx context.Context) tea.Cmd {
	return func() tea.Msg {
		pools, err := ui.LoadPools(ctx, c)
		return poolsMsg{pools: pools, err: err}
	}
}

func (m Model) handlePools(msg poolsMsg) Model {
	if msg.err != nil {
		m.pools = nil
		return m
	}
	m.pools = msg.pools
	// The pools can land after a fast wizard has already reached the type
	// picker (one repo, one agent), the same race handleAgents covers. Take the
	// user back to the pool step they have not seen; anywhere later, the create
	// keeps the default.
	if m.phase == newSessionPhaseTypeSelect && !m.poolStepDone && m.poolStepApplies() {
		m.enterPoolStep()
	}
	return m
}

// poolStepApplies reports whether the wizard asks for any pool choice.
func (m *Model) poolStepApplies() bool {
	return m.mainPoolStepApplies() || m.companionPoolStepApplies()
}

// mainPoolStepApplies reports whether the wizard asks for both pool choices: a
// Claude session, at least one vendor pool, and no explicit account.
func (m *Model) mainPoolStepApplies() bool {
	return m.initialAgent == ui.ClaudeAgentName && len(m.pools) > 0 && !m.initialAccountSet
}

// companionPoolStepApplies reports whether the wizard asks only where a Codex or
// Antigravity session's Claude subagents run. The agent's own account is
// independent of it, so an explicit account does not hide the step.
func (m *Model) companionPoolStepApplies() bool {
	return ui.HasClaudeSubagents(m.initialAgent) && len(m.pools) > 0
}

func (m *Model) mainPoolOptions() []ui.PoolOption { return ui.MainPoolOptions(m.pools) }

func (m *Model) subagentPoolOptions() []ui.PoolOption {
	repoDefault := m.selectedRepo().GetDefaultSubagentPool()
	if m.companionPoolStepApplies() {
		return ui.CompanionPoolOptions(m.pools, repoDefault)
	}
	return ui.SubagentPoolOptions(m.pools, m.pool, repoDefault)
}

// enterPoolStep opens the first pool step the agent has: the main-agent pool
// for Claude, the subagent pool alone for a Codex, Antigravity or Grok session.
func (m *Model) enterPoolStep() {
	if m.mainPoolStepApplies() {
		m.enterPoolSelect()
		return
	}
	m.pool = ""
	m.poolStepDone = false
	m.enterSubagentPoolSelect()
}

// enterPoolSelect opens the main-agent pool step on the current choice.
func (m *Model) enterPoolSelect() {
	m.phase = newSessionPhasePoolSelect
	m.poolStepDone = false
	m.poolTable = ui.Table{}
	m.buildPoolTable()
}

// enterSubagentPoolSelect opens the subagent step on the current choice, or on
// its default row when that choice is no longer offered (the main pool changed
// to the one it named, or another repo was picked).
func (m *Model) enterSubagentPoolSelect() {
	if !ui.PoolPickOffered(m.subagentPoolOptions(), m.subagentPool) {
		m.subagentPool = nil
	}
	m.phase = newSessionPhaseSubagentPoolSelect
	m.subagentPoolTable = ui.Table{}
	m.buildSubagentPoolTable()
}

// clearPoolChoice forgets both choices, for a session that no longer offers them.
func (m *Model) clearPoolChoice() {
	m.pool, m.subagentPool = "", nil
	m.poolStepDone = false
}

func (m *Model) buildPoolTable() {
	opts := m.mainPoolOptions()
	cursor := ui.PoolOptionIndex(opts, m.pool)
	if len(m.poolTable.Rows()) > 0 {
		cursor = tableCursor(m.poolTable, len(opts))
	}
	m.buildPoolPickerTable(&m.poolTable, opts, cursor)
}

func (m *Model) buildSubagentPoolTable() {
	opts := m.subagentPoolOptions()
	cursor := ui.PoolPickIndex(opts, m.subagentPool)
	if len(m.subagentPoolTable.Rows()) > 0 {
		cursor = tableCursor(m.subagentPoolTable, len(opts))
	}
	m.buildPoolPickerTable(&m.subagentPoolTable, opts, cursor)
}

func (m *Model) buildPoolPickerTable(t *ui.Table, opts []ui.PoolOption, cursor int) {
	cols, rows := ui.PoolPickerContent(opts, cursor)
	m.rebuildTable(t, cols, rows, m.poolTableHeight(len(opts)), cursor)
}

func (m Model) poolTableHeight(rows int) int {
	footerLines := ui.ActionBarLineCount(m.width, []string{"[enter] select"}, []string{"[esc] back"})
	return ui.ClampedTableHeight(rows, m.height, ui.BannerOverhead+6+footerLines) // header + description + gaps + action bar
}

// keyPoolSelect handles keys in the main-agent pool picker.
func (m Model) keyPoolSelect(msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		return m.backToAgentOrRepo(), nil
	case "enter":
		opts := m.mainPoolOptions()
		if idx := m.poolTable.Cursor(); idx >= 0 && idx < len(opts) {
			m.pool = opts[idx].Value
			m.enterSubagentPoolSelect()
		}
		return m, nil
	}
	var cmd tea.Cmd
	m.poolTable, cmd = m.poolTable.Update(msg)
	return m, cmd
}

// keySubagentPoolSelect handles keys in the subagent pool picker.
func (m Model) keySubagentPoolSelect(msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		if m.companionPoolStepApplies() {
			return m.backToAgentOrRepo(), nil
		}
		m.enterPoolSelect()
		return m, nil
	case "enter":
		opts := m.subagentPoolOptions()
		if idx := m.subagentPoolTable.Cursor(); idx >= 0 && idx < len(opts) {
			m.subagentPool = ui.PoolPickOf(opts[idx])
			m.poolStepDone = true
			m.phase = newSessionPhaseTypeSelect
			m.buildTypeTable()
		}
		return m, nil
	}
	var cmd tea.Cmd
	m.subagentPoolTable, cmd = m.subagentPoolTable.Update(msg)
	return m, cmd
}

// backToAgentOrRepo goes to the nearest picker before the pool step: the agent
// picker, then the repo picker, else it cancels the wizard.
func (m Model) backToAgentOrRepo() Model {
	if len(m.agents) > 1 {
		m.phase = newSessionPhaseAgentSelect
		m.buildAgentTable()
		return m
	}
	if len(m.repos) > 1 {
		m.phase = newSessionPhaseRepoSelect
		return m
	}
	m.cancel = true
	return m
}

// applyPoolChoice puts the pool choices on a create request. It sends a field
// only for a choice that differs from the default, and nothing at all for a
// session that no longer offers the step (the agent changed after a choice). An
// explicit empty subagent pool is a choice: it overrides the repo's default.
func (m *Model) applyPoolChoice(req *pb.CreateSessionRequest) {
	if !m.poolStepApplies() {
		return
	}
	// Copy to locals so the request owns the memory, as for agent_name.
	if m.mainPoolStepApplies() && m.pool != "" {
		pool := m.pool
		req.Pool = &pool
	}
	if m.subagentPool != nil {
		subagentPool := *m.subagentPool
		req.SubagentPool = &subagentPool
	}
}

func (m Model) renderPoolSelect() string {
	return m.renderPoolPicker(ui.PoolMainDescription, m.poolTable)
}

func (m Model) renderSubagentPoolSelect() string {
	description := ui.PoolSubagentDescription
	if m.companionPoolStepApplies() {
		description = ui.PoolCompanionDescription
	}
	return m.renderPoolPicker(description, m.subagentPoolTable)
}

func (m Model) renderPoolPicker(description string, t ui.Table) string {
	var b strings.Builder
	b.WriteString(m.headerView())
	b.WriteString(lipgloss.NewStyle().Padding(0, 2).Foreground(ui.ColorMuted).Render(description))
	b.WriteString("\n\n")
	b.WriteString(lipgloss.NewStyle().Padding(0, 1).Render(t.View()))
	b.WriteString("\n")
	b.WriteString(ui.ActionBarWidth(m.width, []string{"[enter] select"}, []string{"[esc] back"}))
	return b.String()
}
