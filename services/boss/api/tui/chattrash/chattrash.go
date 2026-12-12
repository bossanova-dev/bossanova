// Package chattrash is the screen listing one session's deleted chats. A
// deleted chat moves to its session's trash; this screen puts it back. Trashed
// chats are removed for good only when their session is.
package chattrash

import (
	"context"
	"strings"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/domain/display"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// Client is the daemon capability consumed by this screen.
type Client = ui.ChatTrashClient

// ListMsg carries the trashed chats of SessionID. A screen ignores one for
// another session, so a slow read for an earlier screen never fills this one.
type ListMsg struct {
	SessionID string
	Chats     []*pb.AgentChat
	Err       error
}

// ChatRestoredMsg carries the result of restoring one chat of SessionID.
type ChatRestoredMsg struct {
	SessionID      string
	AgentSessionID string
	Err            error
}

// Model lists a session's trashed chats and restores the selected one.
type Model struct {
	client    Client
	ctx       context.Context
	sessionID string
	spinner   spinner.Model

	chats      []*pb.AgentChat
	table      ui.Table
	loading    bool
	restoring  bool
	err        error
	status     string
	cancel     bool
	restoredID string

	width  int
	height int
}

// NewModel creates the screen for sessionID's trash.
func NewModel(c Client, ctx context.Context, sessionID string) Model {
	return Model{
		client:    c,
		ctx:       ctx,
		sessionID: sessionID,
		spinner:   ui.NewStatusSpinner(),
		loading:   true,
		table:     ui.NewBossTable(nil, nil, 0),
	}
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(m.spinner.Tick, m.fetch())
}

func (m Model) fetch() tea.Cmd {
	c, ctx, sessionID := m.client, m.ctx, m.sessionID
	return func() tea.Msg {
		chats, err := c.ListTrashedChats(ctx, sessionID)
		return ListMsg{SessionID: sessionID, Chats: chats, Err: err}
	}
}

func (m Model) restore(agentSessionID string) tea.Cmd {
	c, ctx, sessionID := m.client, m.ctx, m.sessionID
	return func() tea.Msg {
		_, err := c.RestoreChat(ctx, sessionID, agentSessionID)
		return ChatRestoredMsg{SessionID: sessionID, AgentSessionID: agentSessionID, Err: err}
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.buildTable()
		return m, nil
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	case ListMsg:
		if msg.SessionID != m.sessionID {
			return m, nil
		}
		m.loading = false
		m.chats, m.err = msg.Chats, msg.Err
		m.buildTable()
		return m, nil
	case ChatRestoredMsg:
		if msg.SessionID != m.sessionID {
			return m, nil
		}
		m.restoring = false
		if msg.Err != nil {
			m.status = ui.RPCStatusMessage("Restore failed", msg.Err)
			m.buildTable()
			return m, nil
		}
		m.restoredID = msg.AgentSessionID
		return m, nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "esc" {
		m.cancel = true
		return m, nil
	}
	if m.err != nil || m.loading || m.restoring {
		return m, nil
	}
	switch msg.String() {
	case "r", "enter":
		chat := m.selectedChat()
		if chat == nil {
			return m, nil
		}
		m.restoring = true
		m.status = ""
		m.table.SetHeight(m.tableHeight())
		return m, m.restore(chat.GetAgentSessionId())
	}
	var cmd tea.Cmd
	m.table, cmd = m.table.Update(msg)
	m.buildTable()
	return m, cmd
}

func (m *Model) buildTable() {
	titles := make([]string, len(m.chats))
	agents := make([]string, len(m.chats))
	trashed := make([]string, len(m.chats))
	for i, chat := range m.chats {
		titles[i] = chatTitle(chat)
		agents[i] = chat.GetAgentName()
		trashed[i] = "-"
		if chat.GetTrashedAt() != nil {
			trashed[i] = display.RelativeTime(chat.GetTrashedAt().AsTime())
		}
	}
	cols := []ui.ResponsiveColumn{
		{Col: ui.CursorColumn, Priority: 0, MinWidth: 1},
		textColumn("CHAT", titles, 60, 0),
		textColumn("AGENT", agents, 12, 2),
		textColumn("DELETED", trashed, 12, 1),
	}
	fitted := ui.FitColumnsIndexed(cols, ui.FitAvailWidth(m.width, 1))
	fittedCols := ui.FittedColumns(fitted)

	cursor := m.table.Cursor()
	if cursor >= len(m.chats) {
		cursor = len(m.chats) - 1
	}
	cursor = max(cursor, 0)
	rows := make([]table.Row, len(m.chats))
	for i := range rows {
		rows[i] = ui.ProjectRow(fitted, table.Row{cursorMark(i == cursor), titles[i], agents[i], trashed[i]})
	}
	ui.SetTableContent(&m.table, fittedCols, rows)
	m.table.SetWidth(ui.ColumnsWidth(fittedCols))
	m.table.SetHeight(m.tableHeight())
	m.table.SetCursor(cursor)
}

// textColumn sizes a column to its widest cell, capped at maxWidth. A lower
// priority survives a narrower terminal.
func textColumn(title string, cells []string, maxWidth, priority int) ui.ResponsiveColumn {
	width := display.MaxColWidth(title, cells, maxWidth) + ui.TableColumnSep
	return ui.ResponsiveColumn{Col: table.Column{Title: title, Width: width}, Priority: priority, MinWidth: 1}
}

// cursorMark is the cursor column's cell: the chevron on the selected row.
func cursorMark(selected bool) string {
	if selected {
		return ui.CursorChevron
	}
	return ""
}

func chatTitle(chat *pb.AgentChat) string {
	if title := strings.TrimSpace(chat.GetTitle()); title != "" {
		return title
	}
	return "New chat"
}

func (m Model) selectedChat() *pb.AgentChat {
	cursor := m.table.Cursor()
	if cursor < 0 || cursor >= len(m.chats) {
		return nil
	}
	return m.chats[cursor]
}

func actionBar(width int, hasRows bool) string {
	if hasRows {
		return ui.ActionBarWidth(width, []string{"[r/enter] restore"}, []string{"[esc] back"})
	}
	return ui.ActionBarWidth(width, []string{"[esc] back"})
}

func (m Model) tableHeight() int {
	actionLines := 1
	if !m.restoring && len(m.chats) > 0 {
		actionLines = ui.ActionBarLineCount(m.width, []string{"[r/enter] restore"}, []string{"[esc] back"})
	}
	overhead := ui.BannerOverhead + 1 + ui.ActionBarPadY + actionLines
	if m.status != "" {
		overhead++
	}
	return ui.ClampedTableHeight(len(m.chats), m.height, overhead)
}

func (m Model) View() tea.View {
	if m.err != nil {
		return tea.NewView(ui.RenderError(ui.RPCErrorMessage(m.err), m.width) + "\n" + ui.StyleActionBar.Render("[esc] back"))
	}
	if m.loading {
		return tea.NewView(lipgloss.NewStyle().Padding(0, 2).Render("Loading deleted chats…"))
	}
	var b strings.Builder
	if len(m.chats) == 0 {
		b.WriteString(lipgloss.NewStyle().Padding(0, 2).Render("No deleted chats in this session."))
		b.WriteString("\n")
		b.WriteString(actionBar(m.width, false))
		return tea.NewView(b.String())
	}
	b.WriteString(lipgloss.NewStyle().Padding(0, 1).Render(m.table.View()))
	b.WriteString("\n")
	if m.restoring {
		b.WriteString(lipgloss.NewStyle().Padding(ui.ActionBarPadY, 2).Render(m.spinner.View() + "Restoring…"))
		return tea.NewView(b.String())
	}
	if m.status != "" {
		b.WriteString(lipgloss.NewStyle().Padding(0, 2).Render(m.status))
		b.WriteString("\n")
	}
	b.WriteString(actionBar(m.width, true))
	return tea.NewView(b.String())
}

// Cancelled reports that the user left the screen.
func (m Model) Cancelled() bool { return m.cancel }

// RestoredChatID is the chat the latest successful restore brought back.
func (m Model) RestoredChatID() string { return m.restoredID }

// ModalOrBusy reports whether a chat restore is in flight or awaiting transition.
func (m Model) ModalOrBusy() bool { return m.restoring || m.restoredID != "" }

// SessionID is the session whose trash this screen shows.
func (m Model) SessionID() string { return m.sessionID }

func (m *Model) SetSize(width, height int) { m.width, m.height = width, height }
func (m *Model) Table() *ui.Table          { return &m.table }
func (m Model) TableHeight() int           { return m.tableHeight() }
func (m Model) Width() int                 { return m.width }
func (m Model) Height() int                { return m.height }
func (m *Model) SetHeight(height int)      { m.height = height }
