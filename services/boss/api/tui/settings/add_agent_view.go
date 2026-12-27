package settings

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/recurser/boss/api/tui/ui"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// The lines around the list: search, blanks, status and the action bar.
const addAgentChrome = 10

var addAgentText = lipgloss.NewStyle().Padding(0, 2)

func (m AddAgentModel) View() tea.View {
	var b strings.Builder
	if err := m.Err(); err != nil {
		b.WriteString(ui.RenderError(errorWords(err), m.width))
		b.WriteString("\n")
	}
	switch {
	case m.isRemoving:
		m.viewRemoving(&b)
	case m.form != addAgentNoForm:
		m.viewForm(&b)
	default:
		m.viewList(&b)
	}
	return tea.NewView(b.String())
}

func (m AddAgentModel) viewList(b *strings.Builder) {
	b.WriteString(addAgentText.Render(m.search.View()))
	b.WriteString("\n\n")
	shown := m.shown()
	switch {
	case !m.loaded:
		b.WriteString(addAgentText.Render(ui.StyleSubtle.Render("Reading the list of agents…")))
		b.WriteString("\n")
	case len(shown) == 0 && m.loadErr == nil:
		b.WriteString(addAgentText.Render(ui.StyleSubtle.Render("No agent matches. Press tab to add one by its command.")))
		b.WriteString("\n")
	}
	names := 0
	for _, a := range shown {
		names = max(names, lipgloss.Width(a.GetDisplayName()))
	}
	names = min(names, 24)
	first, last := visibleRange(m.cursor, len(shown), m.height-addAgentChrome)
	for i := first; i < last; i++ {
		b.WriteString(m.agentRow(shown[i], i == m.cursor, names))
		b.WriteString("\n")
	}
	if last-first < len(shown) {
		b.WriteString(addAgentText.Render(ui.StyleSubtle.Render(fmt.Sprintf("%d of %d", m.cursor+1, len(shown)))))
		b.WriteString("\n")
	}
	if m.notice != "" {
		b.WriteString("\n")
		b.WriteString(addAgentText.Render(m.notice))
		b.WriteString("\n")
	}
	var actions []string
	if a := m.selected(); a != nil && !isInstalling(a) {
		actions = append(actions, "[enter] "+enterAction(a))
	}
	if m.selected().GetState() == pb.AgentInstallState_AGENT_INSTALL_STATE_ADDED {
		actions = append(actions, "[ctrl+d] remove")
	}
	b.WriteString(ui.ActionBarWidth(m.width, actions, []string{"[tab] add by its command"}, []string{"[esc] back"}))
}

func enterAction(a *pb.AddableAgent) string {
	switch a.GetState() {
	case pb.AgentInstallState_AGENT_INSTALL_STATE_ADDED:
		return "set a key"
	case pb.AgentInstallState_AGENT_INSTALL_STATE_FAILED:
		return "try again"
	case pb.AgentInstallState_AGENT_INSTALL_STATE_UNSPECIFIED, pb.AgentInstallState_AGENT_INSTALL_STATE_AVAILABLE,
		pb.AgentInstallState_AGENT_INSTALL_STATE_INSTALLING, pb.AgentInstallState_AGENT_INSTALL_STATE_COMMAND_ONLY:
	}
	return "add"
}

func (m AddAgentModel) agentRow(a *pb.AddableAgent, isSelected bool, names int) string {
	name := ansi.Truncate(a.GetDisplayName(), names, "…")
	name += strings.Repeat(" ", names-lipgloss.Width(name))
	state, detail := "", a.GetDescription()
	switch a.GetState() {
	case pb.AgentInstallState_AGENT_INSTALL_STATE_INSTALLING:
		state = fmt.Sprintf("%d%%", a.GetDownloadPercent())
	case pb.AgentInstallState_AGENT_INSTALL_STATE_ADDED:
		state = "Added"
	case pb.AgentInstallState_AGENT_INSTALL_STATE_FAILED:
		detail = ui.StyleStatusDanger.Render(a.GetFailure())
	case pb.AgentInstallState_AGENT_INSTALL_STATE_COMMAND_ONLY:
		state = "By its command"
	case pb.AgentInstallState_AGENT_INSTALL_STATE_UNSPECIFIED, pb.AgentInstallState_AGENT_INSTALL_STATE_AVAILABLE:
	}
	if state != "" {
		detail = state + ui.StyleSubtle.Render(" · "+detail)
	} else if a.GetState() != pb.AgentInstallState_AGENT_INSTALL_STATE_FAILED {
		detail = ui.StyleSubtle.Render(detail)
	}
	marker := "  "
	if isSelected {
		marker, name = ui.CursorChevron+" ", ui.StyleSelected.Render(name)
	}
	line := marker + name + "  " + detail
	if m.width > 0 {
		line = ansi.Truncate(line, m.width-addAgentText.GetHorizontalPadding(), "…")
	}
	return addAgentText.Render(line)
}

func (m AddAgentModel) viewForm(b *strings.Builder) {
	title, labels := "Add an agent by its command", [2]string{"Name", "Command"}
	hint := "For an agent already installed on this computer that speaks the Agent Client Protocol."
	if m.form == addAgentKeyForm {
		title, labels = "A key for "+m.subject.GetDisplayName(), [2]string{"Name", "Key"}
		hint = "Kept only on this computer."
	}
	b.WriteString(ui.StyleTitle.Render(title))
	b.WriteString("\n\n")
	for i, field := range m.fields {
		b.WriteString(addAgentText.Render(fmt.Sprintf("%-9s%s", labels[i], field.View())))
		b.WriteString("\n")
	}
	b.WriteString("\n")
	b.WriteString(addAgentText.Width(m.width).Render(ui.StyleSubtle.Render(hint)))
	b.WriteString("\n")
	action := "[enter] next"
	if m.field == 1 {
		action = "[enter] save"
	}
	if m.isBusy {
		action = "Saving…"
	}
	b.WriteString(ui.ActionBarWidth(m.width, []string{action, "[tab] other field"}, []string{"[esc] cancel"}))
}

func (m AddAgentModel) viewRemoving(b *strings.Builder) {
	b.WriteString(ui.StyleTitle.Render("Remove " + m.subject.GetDisplayName() + "?"))
	b.WriteString("\n\n")
	b.WriteString(addAgentText.Width(m.width).Render("Its open chats end. What they wrote stays on this computer. The keys you gave it are deleted."))
	b.WriteString("\n")
	b.WriteString(ui.ActionBarWidth(m.width, []string{"[y/enter] remove", "[n/esc] cancel"}))
}

// visibleRange is the part of a list of total rows to draw so that the cursor
// is in it. Rows that are not positive mean the height is unknown: draw all.
func visibleRange(cursor, total, rows int) (first, last int) {
	if rows <= 0 || rows >= total {
		return 0, total
	}
	first = max(0, min(cursor-rows/2, total-rows))
	return first, first + rows
}
