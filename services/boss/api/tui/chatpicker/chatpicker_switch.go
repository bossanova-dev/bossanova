package chatpicker

import (
	"fmt"
	"time"

	"charm.land/bubbles/v2/table"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/domain/display"

	// The chat picker's switch-account concern (BOS-171) — loading the rotation
	// accounts, building and driving the picker overlay, and the SwitchSessionAgentAccount
	// command plus its label helpers. Split out of chatpicker.go (BOS-527); the
	// declarations are unchanged.

	tea "charm.land/bubbletea/v2"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/proto"
)

// loadSwitchAccounts lists the registered rotation accounts for the given
// provider (the chat's agent name) off the update loop. Errors resolve to an
// empty list via switchAccountsLoadedMsg — the picker still opens with the
// unmanaged local credentials row.
func (m Model) loadSwitchAccounts(provider string) tea.Cmd {
	c := m.client
	ctx := m.ctx
	return func() tea.Msg {
		accounts, err := c.ListAgentAccounts(ctx, provider, false)
		return switchAccountsLoadedMsg{accounts: accounts, err: err}
	}
}

func shouldShowUnmanagedSwitchOption(accounts []*pb.AgentAccount, currentAccountID string) bool {
	return len(accounts) == 0 || currentAccountID == ""
}

// currentSwitchAccount returns the account the chat being switched runs on, ""
// for the unmanaged local credentials. The chat's own binding wins: sibling
// chats and chats on another agent can each run on a different account than the
// session. known is false when neither the chat nor the session says.
func (m Model) currentSwitchAccount() (accountID string, known bool) {
	var chat *pb.AgentChat
	for _, c := range m.chats {
		if c.GetAgentSessionId() == m.switchTargetChatID {
			chat = c
			break
		}
	}
	if chat != nil && chat.AccountId != nil {
		return chat.GetAccountId(), true
	}
	if m.session == nil {
		return "", false
	}
	// The session's account belongs to its own agent, so a chat on another
	// agent with no binding runs on the unmanaged credentials.
	chatAgent, sessionAgent := chat.GetAgentName(), m.session.GetAgentName()
	if chatAgent != "" && sessionAgent != "" && chatAgent != sessionAgent {
		return "", true
	}
	return m.session.GetAccountId(), true
}

// buildSwitchAccountTable populates m.switchAccountTable. Registered accounts
// are always shown; the unmanaged row is only shown when it is the fallback or
// current binding. The chat's current account reads "current" in STATUS and
// starts selected; a cooldown or failed health still shows in its own column.
func (m *Model) buildSwitchAccountTable() {
	currentID, currentKnown := m.currentSwitchAccount()
	currentRow := -1
	showUnmanaged := shouldShowUnmanagedSwitchOption(m.switchAccounts, currentID)
	rowCount := len(m.switchAccounts)
	if showUnmanaged {
		rowCount++
	}
	others := m.otherAgents()
	rowCount += len(others)
	labels := make([]string, rowCount)
	providers := make([]string, rowCount)
	statuses := make([]string, rowCount)
	healths := make([]string, rowCount)
	weeks := make([]string, rowCount)
	cooldowns := make([]string, rowCount)
	offset := 0
	if showUnmanaged {
		labels[0] = display.UnmanagedLocalCredentialsLabel
		statuses[0] = "system"
		if currentKnown && currentID == "" {
			currentRow = 0
		}
		offset = 1
	}
	now := time.Now()
	for i, a := range m.switchAccounts {
		row := i + offset
		labels[row] = ui.AgentAccountRowLabel(a)
		providers[row] = a.GetProvider()
		statuses[row] = a.GetStatus()
		healths[row] = ui.AgentAccountHealthLabel(a)
		weeks[row] = switchAccountWeekLabel(a, now)
		cooldowns[row] = switchAccountCooldownLabel(a, now)
		if reason := switchAccountDisabledReason(a, now); reason != "" {
			if reason == "failed" {
				healths[row] = reason
			} else {
				statuses[row] = reason
			}
		}
		if currentKnown && a.GetId() == currentID {
			currentRow = row
		}
	}
	if currentRow >= 0 {
		statuses[currentRow] = "current"
	}
	for i, agent := range others {
		row := offset + len(m.switchAccounts) + i
		labels[row] = "Continue with " + agentTitle(agent.Name)
		providers[row] = agent.Name
	}

	rcols := []ui.ResponsiveColumn{
		{Col: ui.CursorColumn, Priority: 0, MinWidth: 1},
		{Col: table.Column{Title: "ACCOUNT", Width: display.MaxColWidth("ACCOUNT", labels, 30) + ui.TableColumnSep}, Priority: 0, MinWidth: 12},
		{Col: table.Column{Title: "PROVIDER", Width: display.MaxColWidth("PROVIDER", providers, 12) + ui.TableColumnSep}, Priority: 4, MinWidth: 4},
		{Col: table.Column{Title: "STATUS", Width: display.MaxColWidth("STATUS", statuses, 12) + ui.TableColumnSep}, Priority: 1, MinWidth: 4},
		{Col: table.Column{Title: "WEEK USED", Width: display.MaxColWidth("WEEK USED", weeks, 14) + ui.TableColumnSep}, Priority: 1, MinWidth: 9},
		{Col: table.Column{Title: "HEALTH", Width: display.MaxColWidth("HEALTH", healths, 10) + ui.TableColumnSep}, Priority: 2, MinWidth: 4},
		{Col: table.Column{Title: "COOLDOWN", Width: display.MaxColWidth("COOLDOWN", cooldowns, 14) + ui.TableColumnSep}, Priority: 3, MinWidth: 4},
	}
	fitted := ui.FitColumnsIndexed(rcols, m.chatPickerTableAvailWidth())
	cols := ui.FittedColumns(fitted)
	rows := make([]table.Row, len(labels))
	for i := range labels {
		status := ui.StyleSubtle.Render(statuses[i])
		if i == currentRow {
			status = statuses[i]
		}
		accountIndex := i - offset
		if accountIndex >= 0 && accountIndex < len(m.switchAccounts) && switchAccountDisabledReason(m.switchAccounts[accountIndex], now) != "" {
			rows[i] = ui.ProjectRow(fitted, table.Row{
				"", // the table draws the chevron
				ui.StyleSubtle.Render(labels[i]),
				ui.StyleSubtle.Render(providers[i]),
				status,
				ui.StyleSubtle.Render(weeks[i]),
				ui.StyleSubtle.Render(healths[i]),
				ui.StyleSubtle.Render(cooldowns[i]),
			})
			continue
		}
		rows[i] = ui.ProjectRow(fitted, table.Row{
			"",
			labels[i],
			providers[i],
			status,
			weeks[i],
			ui.StyleSubtle.Render(healths[i]),
			ui.StyleSubtle.Render(cooldowns[i]),
		})
	}

	m.switchAccountTable = ui.NewBossTable(cols, rows, len(rows)+1)
	m.switchAccountTable.SetCursor(max(currentRow, 0))
	m.switchAccountTable.SetWidth(ui.ColumnsWidth(cols))
}

// selectedSwitchAccount returns the account under the picker's cursor, nil for
// the unmanaged local credentials row.
func (m Model) selectedSwitchAccount() *pb.AgentAccount {
	idx := m.switchAccountTable.Cursor()
	currentID, _ := m.currentSwitchAccount()
	if shouldShowUnmanagedSwitchOption(m.switchAccounts, currentID) {
		idx--
	}
	if idx < 0 || idx >= len(m.switchAccounts) {
		return nil
	}
	return m.switchAccounts[idx]
}

// updateSwitchAccountSelect handles key input while the switch-account picker
// is showing. Esc cancels back to the chat list. Enter on the current account
// closes the picker; on another one it either fires the RPC directly or — when
// the target chat is mid-turn (WORKING) — routes through the confirm dialog
// first (which forces the switch).
func (m Model) updateSwitchAccountSelect(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.pickingAccount = false
		return m, nil
	case "enter", " ", "space":
		m.switchContinueAgent = m.selectedOtherAgent()
		if m.switchContinueAgent != "" {
			return m.startSwitch("")
		}
		account := m.selectedSwitchAccount()
		label := display.UnmanagedLocalCredentialsLabel
		if account != nil {
			label = ui.AgentAccountRowLabel(account)
		}
		// Enter lands on the current account by default, so it must change
		// nothing. The daemon can't be left to decide: it reads a chat with no
		// binding of its own as unmanaged, and would restart it on the session's
		// account.
		if currentID, known := m.currentSwitchAccount(); known && account.GetId() == currentID {
			m.pickingAccount = false
			m.statusMsg = ""
			m.switchNotice = "already on " + label
			return m, nil
		}
		if reason := switchAccountDisabledReason(account, time.Now()); reason != "" {
			m.statusMsg = fmt.Sprintf("%s is %s — can't switch to it right now", label, reason)
			return m, nil
		}
		return m.startSwitch(account.GetId())
	default:
		var cmd tea.Cmd
		m.switchAccountTable, cmd = m.switchAccountTable.Update(msg)
		return m, cmd
	}
}

// startSwitch closes the picker and switches, once the chat may be interrupted.
// The TUI knows the chat's live status locally, so gate the interrupt on a
// confirm dialog when the target chat is mid-turn rather than sending
// Force=false and reacting to a FailedPrecondition round-trip.
func (m Model) startSwitch(accountID string) (Model, tea.Cmd) {
	m.switchSelectedAccount = accountID
	m.pickingAccount = false
	if m.daemonStatuses[m.switchTargetChatID] == ui.StatusWorking {
		m.confirm = confirmSwitch
		return m, nil
	}
	m.switching = true
	return m, m.switchAccountCmd(false)
}

// switchAccountDisabledReason mirrors the web switch picker: disabled,
// health==failed, and cooling accounts are visible but not selectable.
func switchAccountDisabledReason(a *pb.AgentAccount, now time.Time) string {
	if a == nil {
		return ""
	}
	if a.GetStatus() == "disabled" {
		return "disabled"
	}
	if a.GetHealth() == "failed" {
		return "failed"
	}
	if ts := a.GetCooldownUntil(); ts != nil && ts.AsTime().After(now) {
		return "cooling"
	}
	return ""
}

// switchAccountWeekLabel is how much of its week an account has used and when the
// week ends, which it shows at 0% too: "0% (6d)".
func switchAccountWeekLabel(a *pb.AgentAccount, now time.Time) string {
	used, left, ok := ui.AgentAccountUtilParts(a.GetUsage(), a.GetUsage().GetUtil_7D(), a.GetUsage().GetReset_7D(), now)
	if !ok {
		return "—"
	}
	if left == "" {
		return used
	}
	return used + " (" + left + ")"
}

func switchAccountCooldownLabel(a *pb.AgentAccount, now time.Time) string {
	if a == nil || a.GetCooldownUntil() == nil {
		return "—"
	}
	until := a.GetCooldownUntil().AsTime()
	if !until.After(now) {
		return "—"
	}
	return "cooling " + ui.CompactFutureDuration(until.Sub(now))
}

// switchAccountCmd runs SwitchSessionAgentAccount off the update loop. Captures
// everything by value so the model copy is safe under bubbletea.
func (m Model) switchAccountCmd(force bool) tea.Cmd {
	c := m.client
	ctx := m.ctx
	sessionID := m.sessionID
	accountID := m.switchSelectedAccount
	chatID := m.switchTargetChatID
	agentName := m.switchContinueAgent
	return func() tea.Msg {
		resp, err := c.SwitchSessionAgentAccount(ctx, &pb.SwitchSessionAgentAccountRequest{
			SessionId:         sessionID,
			AccountId:         accountID,
			AgentSessionId:    proto.String(chatID),
			ContinueWithAgent: agentName,
			Force:             force,
		})
		return SwitchAgentAccountResultMsg{Resp: resp, Err: err}
	}
}
