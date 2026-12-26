package chatpicker

import (
	"slices"
	"sort"
	"time"

	"github.com/recurser/boss/api/tui/ui"

	// One named handler per top-level message arm of Model.Update
	// (BOS-527). Each keeps the original arm's body verbatim and the original
	// (tea.Model, tea.Cmd) shape, so the value receiver still carries every
	// in-flight-marker mutation forward exactly as the inline arm did.

	tea "charm.land/bubbletea/v2"

	"github.com/recurser/bossalib/archiverefusal"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/telemetry"
)

func (m Model) handleSession(msg SessionMsg) (tea.Model, tea.Cmd) {
	m.session = msg.Session
	m.refreshChatLabels()
	timeline := m.syncTimeline()
	return m, tea.Batch(m.listChats(), m.fetchRepoWebLink(), timeline)
}

func (m Model) handleRepoWebLink(msg repoWebLinkMsg) (tea.Model, tea.Cmd) {
	// Discard a stale in-flight fetch (e.g. one started before a PR existed)
	// whose repo/PR no longer matches the current session; otherwise it could
	// overwrite a freshly installed PR link with the old plain repo URL.
	if msg.repoID != m.session.GetRepoId() || msg.prNumber != int(m.session.GetPrNumber()) {
		return m, nil
	}
	m.repoWebLink = msg.link
	return m, nil
}

func (m Model) handleAgents(msg agentsMsg) (tea.Model, tea.Cmd) {
	// Errors are non-fatal: an empty agent list collapses the picker
	// to its single-agent UX (skip the agent-select phase entirely).
	if msg.err == nil {
		m.agents = msg.agents
	}
	return m, nil
}

func (m Model) handleChatsListed(msg ChatsListedMsg) (tea.Model, tea.Cmd) {
	m.loading = false
	if msg.Err != nil {
		m.err = msg.Err
		return m, nil
	}
	m.chats = msg.Chats
	m.chatsGen++
	m.daemonStatuses = msg.DaemonStatuses
	m.daemonLastOutput = msg.DaemonLastOutput
	m.daemonWaitingReasons = msg.DaemonWaitingReasons
	m.daemonPhases = msg.DaemonPhases
	sortChatsNewestFirst(m.chats)
	m.buildTableRows()
	// Highlight the chat the caller named (the chat the user just left, or the
	// attention target); when it is no longer listed, use the default cursor.
	target := slices.IndexFunc(m.chats, func(c *pb.AgentChat) bool {
		return m.highlightID != "" && c.AgentSessionId == m.highlightID
	})
	if target == -1 {
		target = m.defaultCursor()
	}
	if target >= 0 {
		m.table.SetCursor(m.chatRowIndex(target))
	}
	// Hoisted: the return would otherwise read m in the same expression list as
	// this pointer-receiver mutation, an order the Go spec leaves unspecified.
	armedFetch := m.syncArmedCallbacks()
	timeline := m.syncTimeline()
	return m, tea.Batch(m.backfillTitles(), armedFetch, timeline)
}

// defaultCursor is the full-list index of the visible chat to focus when none was named.
// A chat waiting on the user (BOS-494) is actionable now, so it wins over a
// newer working/idle chat; among several, the longest-waiting one (oldest
// chatLastActive). With no question chat it is the first working, idle or
// limited chat, and -1 when there is none.
func (m Model) defaultCursor() int {
	target, fallback := -1, -1
	var oldestWait time.Time
	for _, row := range m.visibleChatRows() {
		i := row.chatIndex
		if i == earlierToggleChatIndex {
			continue
		}
		chat := m.chats[i]
		switch m.daemonStatuses[chat.AgentSessionId] {
		case ui.StatusQuestion:
			if wait := m.chatLastActive(chat); target == -1 || wait.Before(oldestWait) {
				target, oldestWait = i, wait
			}
		case ui.StatusWorking, ui.StatusIdle, ui.StatusLimited:
			if fallback == -1 {
				fallback = i
			}
		}
	}
	if target == -1 {
		return fallback
	}
	return target
}

func (m Model) handleTitlesBackfilled(msg chatTitlesBackfilledMsg) (tea.Model, tea.Cmd) {
	m.chatsGen++
	for i, chat := range m.chats {
		if title, ok := msg.updates[chat.AgentSessionId]; ok {
			m.chats[i].Title = title
		}
	}
	m.buildTableRows()
	return m, nil
}

func (m Model) handleChatDeleted(msg chatDeletedMsg) (tea.Model, tea.Cmd) {
	m.chatsGen++
	if msg.agentSessionID == m.deletingAgentSessionID {
		m.deletingAgentSessionID = ""
	}
	if msg.err != nil {
		m.statusMsg = ui.RPCStatusMessage("Delete failed", msg.err)
		m.buildTableRows()
		return m, nil
	}
	m.trashedChats++
	selected, toggleSelected := m.selectedChat(), m.earlierRowSelected()
	for i, chat := range m.chats {
		if chat.AgentSessionId == msg.agentSessionID {
			m.chats = append(m.chats[:i], m.chats[i+1:]...)
			break
		}
	}
	m.buildTableRowsWithSelection(selected, toggleSelected)
	if m.table.Cursor() >= len(m.chatRows) && len(m.chatRows) > 0 {
		m.table.SetCursor(len(m.chatRows) - 1)
	}
	return m, nil
}

// handleChatRenamed settles an inline [r]ename. The optimistic title is already
// on the row, so success refreshes the timeline; a failure restores the previous
// title and reports why, rather than showing a name the daemon rejected.
func (m Model) handleChatRenamed(msg chatRenamedMsg) (tea.Model, tea.Cmd) {
	m.chatsGen++
	if m.renameInFlight > 0 {
		m.renameInFlight--
	}
	if msg.err == nil {
		timeline := m.syncTimeline()
		return m, timeline
	}
	for _, chat := range m.chats {
		if chat.GetAgentSessionId() == msg.agentSessionID {
			chat.Title = msg.previousTitle
			break
		}
	}
	m.statusMsg = ui.RPCStatusMessage("Rename failed", msg.err)
	m.buildTableRows()
	return m, nil
}

func (m Model) handleNewTabResult(msg newTabResultMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.statusMsg = ui.RPCStatusMessage("Couldn't open new tab", msg.err)
		return m, nil
	}
	ui.CaptureViewTelemetry(m.ctx, m.telemetry, telemetry.EventChatAttached, map[string]any{
		"source": "tui",
		"action": "open",
	})
	return m, nil
}

func (m Model) handleWebOpenResult(msg webOpenResultMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		// Shared by the [g]ithub and [l]inear shortcuts, so the message
		// stays generic rather than naming a specific destination.
		m.statusMsg = ui.RPCStatusMessage("Couldn't open browser", msg.err)
	}
	return m, nil
}

func (m Model) handleMergeResult(msg MergeResultMsg) (tea.Model, tea.Cmd) {
	if msg.SessionID != m.sessionID {
		return m, nil // orphan completion from a session the user navigated away from
	}
	m.merging = false
	// No tui_action here: session_merged is captured once in App.handleMergeResult
	// (app_handlers.go), which sees every MergeResultMsg whether or not this
	// picker is still on screen.
	switch {
	case msg.Err != nil:
		m.statusMsg = ui.RPCStatusDetail(msg.Err)
		return m, nil
	case msg.Unsettled:
		m.attentionAction, m.statusNote = ui.AwaitingMerge(msg.SessionID, msg.Text), ""
		return m, nil
	}
	// Merge succeeded — stay on the session-detail view showing merged status
	// so the user can archive in place. The server-side PR state transition
	// lands asynchronously via webhook; HomeModel renders the session as
	// MERGED optimistically until the daemon reconciles (if the user then
	// cancels or archives back to the list).
	m.merged = true
	m.statusMsg, m.statusNote = "", msg.Text
	if m.session.GetRepoShouldArchiveSessionsAfterMerge() {
		// Optimistic latch: the daemon will archive on the merge webhook.
		// Show "Archiving…" immediately, before archive_pending round-trips.
		m.optimisticArchiveLatch = true
	}
	return m, nil
}

func (m Model) handleArchiveResult(msg ArchiveResultMsg) (tea.Model, tea.Cmd) {
	if msg.SessionID != m.sessionID {
		return m, nil // orphan completion from a session the user navigated away from
	}
	m.archiving = false
	// No tui_action here: session_archived is captured once in
	// App.handleArchiveResult (app_handlers.go), which sees every
	// ArchiveResultMsg whether or not this picker is still on screen.
	if _, warning, ok := archiverefusal.From(msg.Err); ok {
		m.confirm, m.discardWarning = confirmDiscardFiles, warning
		m.optimisticArchiveLatch = false
		return m, nil
	}
	if msg.Err != nil {
		m.statusMsg = ui.RPCStatusMessage("Couldn't archive session", msg.Err)
		return m, nil
	}
	m.archived = true
	m.optimisticArchiveLatch = false // archived; drop the optimistic latch
	return m, nil
}

func (m Model) handleWakeResult(msg wakeResultMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.statusMsg = ui.RPCStatusMessage("Wake failed", msg.err)
		return m, nil
	}
	switch msg.resp.GetOutcome() {
	case pb.WakeChatResponse_OUTCOME_ALREADY_LIVE:
		m.statusMsg = "Already live"
	case pb.WakeChatResponse_OUTCOME_RESUMED:
		m.statusMsg = "Resumed"
	case pb.WakeChatResponse_OUTCOME_FRESH_FALLBACK:
		m.statusMsg = wakeFreshFallbackStatus(msg.resp.GetReason())
	default:
		m.statusMsg = "Woken"
	}
	// Refresh statuses so the chat's STATUS column flips off "stopped"
	// without waiting for the next tick.
	return m, m.refreshStatuses()
}

func (m Model) handleSwitchAccountsLoaded(msg switchAccountsLoadedMsg) (tea.Model, tea.Cmd) {
	// Load errors are non-fatal — open the picker with just the System
	// default row so the operator can still switch to account 0.
	if msg.err != nil {
		m.switchAccounts = nil
	} else {
		m.switchAccounts = msg.accounts
	}
	m.pickingAccount = true
	m.buildSwitchAccountTable()
	return m, nil
}

func (m Model) handleSwitchAccountResult(msg SwitchAgentAccountResultMsg) (tea.Model, tea.Cmd) {
	m.switching = false
	// No tui_action here: account_switched is captured once in
	// App.handleSwitchAccountResult (app_handlers.go), which sees every
	// SwitchAgentAccountResultMsg whether or not this picker is still on screen —
	// and Esc during an in-flight switch deliberately leaves it.
	if msg.Err != nil {
		// Surface the daemon's human-readable error (cooling/disabled/other)
		// on the same notice line used for success. rpcStatusDetail leaves that
		// answer verbatim and substitutes only when the tunnel carrying it is
		// the thing that failed.
		m.switchNotice = ui.RPCStatusDetail(msg.Err)
		return m, nil
	}
	m.switchNotice = msg.Resp.GetNoticeText()
	// Reload the chat list AND refresh statuses. A fresh-fallback switch
	// (resumed=false) respawns under a NEW agent_session_id, so it creates a
	// new agent_chats row; refreshing statuses alone would leave m.chats stale
	// and the newly spawned pane unselectable until the picker is reopened.
	// listChats picks up the new row; refreshStatuses keeps the session/PR
	// refresh and the STATUS column current.
	return m, tea.Batch(m.listChats(), m.refreshStatuses())
}

func sortChatsNewestFirst(chats []*pb.AgentChat) {
	sort.SliceStable(chats, func(i, j int) bool {
		return chats[i].GetCreatedAt().AsTime().After(chats[j].GetCreatedAt().AsTime())
	})
}

func (m *Model) reconcilePolledChats(msg RefreshMsg) bool {
	if !msg.ChatsListed || m.loading || msg.ChatsGen != m.chatsGen || m.renameInFlight > 0 || m.deletingAgentSessionID != "" {
		return false
	}
	selectedID := m.selectedChat().GetAgentSessionId()
	m.chats = msg.Chats
	sortChatsNewestFirst(m.chats)
	if selectedID == "" {
		return true
	}
	selectedIndex := slices.IndexFunc(m.chats, func(chat *pb.AgentChat) bool { return chat.GetAgentSessionId() == selectedID })
	if selectedIndex >= 0 {
		// New membership may push the selected chat into Earlier. Reveal it
		// before applying new statuses, which retain their normal idle collapse.
		rows := projectChatRows(m.chats, m.daemonStatuses, m.session.GetAttention().GetTargetChatId(), m.highlightID, m.showEarlier)
		if !slices.ContainsFunc(rows, func(row chatPickerRow) bool { return row.chatIndex == selectedIndex }) {
			m.showEarlier = true
		}
	}
	return true
}

func (m Model) handleRefresh(msg RefreshMsg) (tea.Model, tea.Cmd) {
	selected, toggleSelected := m.selectedChat(), m.earlierRowSelected()
	reconciled := m.reconcilePolledChats(msg)
	var refreshWebLink tea.Cmd
	if msg.Session != nil {
		// A PR number appearing (or changing) after the picker opened means
		// the cached repoWebLink still points at the plain repo (or old-PR)
		// URL. Clear it before kicking off the async re-fetch so canOpenGitHub
		// hides [g]ithub during the RPC latency rather than advertising a
		// button that opens the stale page; the refetch reinstalls the link
		// pointing at the new PR.
		prevPR := m.session.GetPrNumber()
		m.session = msg.Session
		m.refreshChatLabels()
		if m.session.GetArchivedAt() != nil {
			// The session was archived out from under us (BOS-46 archive-after-merge,
			// an external merge, or a manual archive elsewhere). Flip the same flag a
			// TUI-initiated archive sets so the app loop returns us to the session list.
			m.archived = true
			m.optimisticArchiveLatch = false // archived; drop the optimistic latch
		}
		// Whether an archive is actually in flight is now the daemon-driven
		// m.session.GetArchivePending() (hydrated from the DisplayTracker), read
		// live off every poll — no longer inferred from MERGED + repo flag, which
		// stayed true forever for a resurrected merged session (BOS-425). Also
		// drop the optimistic merge latch if the repo disabled archive-after-merge
		// while this picker is open, so the latch can't get stuck showing
		// "Archiving…" for an archive the daemon will now skip.
		if !m.session.GetRepoShouldArchiveSessionsAfterMerge() {
			m.optimisticArchiveLatch = false
		}
		// Hand off from the optimistic bridge to the authoritative daemon
		// signal: once the daemon reports the archive actually in flight, drop
		// the latch. isArchiving() keeps rendering the spinner via
		// GetArchivePending() while the archive runs, and when the daemon clears
		// archive_pending (archive completed OR failed — the defer in
		// Lifecycle.ArchiveSession fires on both), the spinner stops from the
		// daemon signal alone. This bounds the latch to the pre-signal window it
		// exists for, so a daemon-side archive that sets then clears
		// archive_pending without archiving (a failed ArchiveSession) can no
		// longer leave a permanently-stuck "Archiving…" spinner (BOS-425).
		// A skipped archive never becomes pending, so drop the latch on the
		// daemon's reason too.
		if m.session.GetArchivePending() || m.session.GetAutoArchiveHold() != pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_UNSPECIFIED {
			m.optimisticArchiveLatch = false
		}
		if m.session.GetPrNumber() != prevPR {
			m.repoWebLink = repoWebLink{}
			refreshWebLink = m.fetchRepoWebLink()
		}
		if m.attentionAction.Waiting != "" {
			if status, isErr, settled := ui.SettleUnansweredMerge(m.session); settled {
				m.attentionAction = ui.AttentionActionState{}
				m.statusMsg, m.statusNote = "", status
				if isErr {
					m.statusMsg, m.statusNote = status, ""
				}
			}
		}
	}
	if msg.DaemonStatuses != nil {
		m.daemonStatuses = msg.DaemonStatuses
		// Assigned in the same branch, deliberately: parseChatStatuses returns
		// both maps together or neither, and a chat whose callback just fired
		// drops out of the reasons map entirely. Gating on the reasons map being
		// non-empty would leave a stale reason on screen forever (BOS-668).
		m.daemonWaitingReasons = msg.DaemonWaitingReasons
		m.daemonPhases = msg.DaemonPhases
	}
	if msg.DaemonLastOutput != nil {
		m.daemonLastOutput = msg.DaemonLastOutput
	}
	// Before the rebuild, so a chat that stopped waiting loses its trigger
	// token in the same frame its reason disappears.
	armedFetch := m.syncArmedCallbacks()
	if reconciled || len(m.chats) > 0 {
		m.buildTableRowsWithSelection(selected, toggleSelected)
	}
	// Until the rename RPC settles the daemon may still label its timeline
	// with the old title. Let completion fetch it under the new label key.
	var timeline tea.Cmd
	if m.renameInFlight == 0 {
		timeline = m.syncTimeline()
	}
	m.table.SetHeight(m.tableHeight())
	return m, tea.Batch(refreshWebLink, armedFetch, timeline)
}

func (m Model) handleErr(msg ErrMsg) (tea.Model, tea.Cmd) {
	m.loading = false
	m.err = msg.Err
	return m, nil
}
