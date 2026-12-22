package chatpicker

// The pool choice for a new chat: after the agent (when more than one runner is
// loaded), a Claude chat on a daemon with at least one third-party (vendor) pool
// asks which pool its main agent runs on and which pool its subagents that name
// no model run on. The table is shared with the new-session wizard
// (ui/poolchoice.go); the rows are not, because a chat has its session's binding
// to inherit (ui/poolchoice_chat.go). Each step's first row, named after the
// session's pool, sends nothing so the chat follows its session; every other row
// sends what its label says, including the explicit empty subagent pool that means the
// chat's own main pool. A chat on any other agent, or a daemon with no vendor
// pool, goes straight to attach.

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/recurser/boss/api/tui/ui"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// poolStage is the pool step a new chat is on.
type poolStage int

const (
	poolStageNone     poolStage = iota // not choosing a pool
	poolStageMain                      // choosing the main agent's pool
	poolStageSubagent                  // choosing the subagents' pool
)

// poolsMsg carries the vendor pools the daemon has, or none when the daemon
// cannot take a pool or the list could not be read. A failed fetch is not fatal:
// a new chat then goes straight to attach, which is today's behaviour.
type poolsMsg struct {
	pools    []agentcred.PoolSummary
	accounts []*pb.AgentAccount
	err      error
}

func fetchPools(c Client, ctx context.Context) tea.Cmd {
	return func() tea.Msg {
		pools, accounts, err := ui.LoadPoolAgentAccounts(ctx, c)
		return poolsMsg{pools: pools, accounts: accounts, err: err}
	}
}

func (m Model) handlePools(msg poolsMsg) Model {
	if msg.err == nil {
		m.pools, m.poolAccounts = msg.pools, msg.accounts
	}
	return m
}

// newChatOffersPools reports whether a new chat on agentName asks for a pool
// choice. An empty name means the chat inherits the session's agent.
func (m Model) newChatOffersPools(agentName string) bool {
	if agentName == "" && m.session != nil {
		agentName = m.session.GetAgentName()
	}
	return agentName == ui.ClaudeAgentName && len(m.pools) > 0
}

// startNewChat leaves the agent decision: it opens the pool step for a Claude
// chat that offers one, else it hands the chat to the attach screen.
func (m Model) startNewChat(agentName string, afterAgentPicker bool) (Model, tea.Cmd) {
	m.newChatAgent = agentName
	m.newChatAfterAgentPicker = afterAgentPicker
	if !m.newChatOffersPools(agentName) {
		return m, m.attachNewChat()
	}
	m.newChatPool, m.newChatSubagentPool = nil, nil
	m.enterPoolStage(poolStageMain)
	return m, nil
}

// attachNewChat switches to the attach screen with the chat's agent and pools.
func (m Model) attachNewChat() tea.Cmd {
	msg := ui.SwitchViewMsg{
		View:      ui.ViewAttach,
		SessionID: m.sessionID,
		AgentName: m.newChatAgent,
	}
	if m.newChatOffersPools(m.newChatAgent) {
		if m.newChatPool != nil {
			msg.Pool = *m.newChatPool
		}
		msg.SubagentPool = m.newChatSubagentPool
	}
	return func() tea.Msg { return msg }
}

// chatInherit is what the new chat takes from its session when a pool is left
// unset: nothing, when the chat runs another agent than its session.
func (m Model) chatInherit() ui.ChatInherit {
	return ui.InheritedChatPools(m.session, m.poolAccounts, m.newChatAgent)
}

func (m Model) poolOptions(stage poolStage) []ui.PoolOption {
	inherit := m.chatInherit()
	if stage == poolStageSubagent {
		mainPool := ""
		if m.newChatPool != nil {
			mainPool = *m.newChatPool
		}
		return ui.ChatSubagentPoolOptions(m.pools, inherit, mainPool)
	}
	return ui.ChatMainPoolOptions(m.pools, inherit)
}

func (m Model) poolChoice(stage poolStage) ui.PoolPick {
	if stage == poolStageSubagent {
		return m.newChatSubagentPool
	}
	return m.newChatPool
}

// enterPoolStage opens a pool step on the current choice, falling back to the
// default row when the subagent choice is no longer offered.
func (m *Model) enterPoolStage(stage poolStage) {
	if stage == poolStageSubagent && !ui.PoolPickOffered(m.poolOptions(stage), m.newChatSubagentPool) {
		m.newChatSubagentPool = nil
	}
	m.poolStage = stage
	m.poolTable = ui.Table{}
	m.buildPoolTable()
}

// buildPoolTable refits the open pool picker, keeping its selection once it has
// rows.
func (m *Model) buildPoolTable() {
	opts := m.poolOptions(m.poolStage)
	cursor := ui.PoolPickIndex(opts, m.poolChoice(m.poolStage))
	if rows := m.poolTable.Rows(); len(rows) > 0 {
		cursor = min(max(m.poolTable.Cursor(), 0), len(opts)-1)
	}
	m.poolTable = ui.PoolPickerTable(opts, cursor, m.chatPickerTableAvailWidth())
}

// updatePoolSelect handles key input while a pool step is showing. Esc goes back
// one step: subagents to main, main to the agent picker it came from or the chat
// list.
func (m Model) updatePoolSelect(msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		if m.poolStage == poolStageSubagent {
			m.enterPoolStage(poolStageMain)
			return m, nil
		}
		m.poolStage = poolStageNone
		if m.newChatAfterAgentPicker {
			m.pickingAgent = true
			m.buildAgentTable()
		}
		return m, nil
	case "enter":
		opts := m.poolOptions(m.poolStage)
		idx := m.poolTable.Cursor()
		if idx < 0 || idx >= len(opts) {
			return m, nil
		}
		if m.poolStage == poolStageMain {
			m.newChatPool = ui.PoolPickOf(opts[idx])
			m.enterPoolStage(poolStageSubagent)
			return m, nil
		}
		m.newChatSubagentPool = ui.PoolPickOf(opts[idx])
		m.poolStage = poolStageNone
		return m, m.attachNewChat()
	default:
		var cmd tea.Cmd
		m.poolTable, cmd = m.poolTable.Update(msg)
		return m, cmd
	}
}

// renderPoolSelect renders the pool step.
func (m Model) renderPoolSelect() string {
	description := ui.PoolMainDescription
	if m.poolStage == poolStageSubagent {
		description = ui.PoolSubagentDescription
	}
	var b strings.Builder
	b.WriteString(lipgloss.NewStyle().Padding(0, 2).Foreground(ui.ColorMuted).Render(description))
	b.WriteString("\n\n")
	b.WriteString(chatPickerContentBlock(m.poolTable.View()))
	b.WriteString("\n")
	b.WriteString(ui.ActionBarWidth(m.width, []string{"[enter] select"}, []string{"[esc] back"}))
	return b.String()
}
