package settings

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/bossalib/kit/config"
)

const securityValueGap = 3

var (
	securityText    = lipgloss.NewStyle().Padding(0, 2)
	securityHeading = lipgloss.NewStyle().Padding(0, 2).Bold(true)
)

func (m SecurityModel) View() tea.View {
	var body string
	switch m.state {
	case securityPickMachine, securityPickRepo:
		body = m.picker.View(m.width)
	case securityRepos:
		body = m.reposView()
	case securityFix:
		body = m.fixView()
	case securityConfirmFull:
		body = m.confirmView("Allow full access?", config.FullCloudControlWarning)
	case securityApprove:
		body = m.approveView()
	case securityPickEncryption:
		body = m.encryptionPickerView()
	case securityConfirmPublic:
		names := make([]string, len(m.edit.repos))
		for i, index := range m.edit.repos {
			names[i] = "  · " + m.markedRepoName(m.repos[index])
		}
		body = m.confirmView("Restrict public repos to View only?", "These public repos will change to View only:\n"+strings.Join(names, "\n"))
	default:
		body = m.overviewView()
	}
	return tea.NewView(body)
}

func (m SecurityModel) block() lipgloss.Style {
	if m.width > 0 {
		return securityText.Width(m.width)
	}
	return securityText
}

func (m SecurityModel) errorLine() string {
	if m.err == nil {
		return ""
	}
	return ui.RenderError(ui.RPCErrorMessage(m.err), m.width) + "\n"
}

func padLabel(label string, width int) string {
	return label + strings.Repeat(" ", max(0, width-lipgloss.Width(label))+securityValueGap)
}

func faintLine(indent int, text string) string {
	return lipgloss.NewStyle().PaddingLeft(indent).Render(ui.StyleSubtle.Render(text)) + "\n"
}

// repoValue is a repo's effective level, faint with its source when it
// follows this computer and bold when the repo has its own setting.
func (m SecurityModel) repoValue(index int) string {
	label := config.CloudControlLabel(m.repoMode(index))
	switch {
	case m.repoNeedsFixing(index):
		return ui.StyleEmphasis.Render(label) + "   " + ui.StyleStatusWarning.Render("⚠ Needs fixing")
	case m.repoChoice(index) == ui.CloudAccessInherit:
		return ui.StyleSubtle.Render(label + " · follows computer")
	}
	return ui.StyleEmphasis.Render(label)
}

func (m SecurityModel) overviewView() string {
	var b strings.Builder
	b.WriteString(ui.StyleTitle.Render("What can the cloud do on this computer?"))
	b.WriteString("\n")
	b.WriteString(faintLine(2, "The cloud is bossanova.dev, the hosted MCP server and cloud crons."))
	b.WriteString(faintLine(2, "Only this computer can change these settings."))
	b.WriteString("\n")
	b.WriteString(m.errorLine())

	keyWidth := max(lipgloss.Width("This computer"), lipgloss.Width("Encryption required"))
	for _, row := range m.rows {
		switch row.kind {
		case securityRowRepo:
			keyWidth = max(keyWidth, lipgloss.Width(m.markedRepoName(m.repos[row.repo])))
		case securityRowDevice:
			keyWidth = max(keyWidth, lipgloss.Width(m.deviceRows[row.device].name))
		default: // the fixed labels are already counted
		}
	}
	valueColumn := ui.FieldRowGutterColumn + 2 + keyWidth + securityValueGap
	exceptions := 0
	reposHeading := func() {
		if exceptions == 0 {
			b.WriteString("\n")
			b.WriteString(securityHeading.Render("Repos with their own access"))
			b.WriteString("\n")
		}
	}
	var devices strings.Builder
	for i, row := range m.rows {
		focused := i == m.cursor
		switch row.kind {
		case securityRowDevice:
			rowData := m.deviceRows[row.device]
			devices.WriteString(ui.RenderFieldRow(focused, padLabel(rowData.name, keyWidth)+m.deviceValue(rowData)))
			devices.WriteString("\n")
			if rowData.join != nil {
				if detail := ui.FormatJoinRowDetail(rowData.join); detail != "" {
					devices.WriteString(faintLine(valueColumn, detail))
				}
			}
		case securityRowMachine:
			mode := config.MachineCloudControl(m.settings)
			b.WriteString(ui.RenderFieldRow(focused, padLabel("This computer", keyWidth)+ui.StyleEmphasis.Render(config.CloudControlLabel(mode))))
			b.WriteString("\n")
			b.WriteString(faintLine(valueColumn, config.CloudControlConsequence(mode)))
		case securityRowEncryption:
			if m.encryptionRequired() {
				b.WriteString(ui.RenderFieldRow(focused, padLabel("Encryption required", keyWidth)+ui.StyleEmphasis.Render("On")))
				b.WriteString("\n")
			} else {
				b.WriteString(ui.RenderFieldRow(focused, padLabel("Encryption required", keyWidth)+ui.StyleStatusWarning.Render("Off")))
				b.WriteString("\n")
				b.WriteString(lipgloss.NewStyle().PaddingLeft(valueColumn).Render(ui.StyleStatusWarning.Render(encryptionOffWarning)) + "\n")
			}
		case securityRowRepo:
			reposHeading()
			exceptions++
			b.WriteString(ui.RenderFieldRow(focused, padLabel(m.markedRepoName(m.repos[row.repo]), keyWidth)+m.repoValue(row.repo)))
			b.WriteString("\n")
		}
	}
	reposHeading()
	b.WriteString(faintLine(4, followersLine(len(m.repos)-exceptions, exceptions)))

	b.WriteString(m.devicesSection(devices.String()))

	actions := []string{"[enter] change", "[r] all repos"}
	if m.firstDeviceRow() >= 0 {
		actions = append(actions, "[d] devices")
	}
	b.WriteString(ui.ActionBarWidth(m.width, append(actions, "[esc] back")))
	return b.String()
}

func followersLine(followers, exceptions int) string {
	switch {
	case followers == 0 && exceptions == 0:
		return "No registered repos."
	case exceptions == 0:
		return fmt.Sprintf("All %s follow this computer.", plural(followers, "repo", "repos"))
	case followers == 1:
		return "1 other repo follows this computer."
	}
	return fmt.Sprintf("%d other repos follow this computer.", followers)
}

func (m SecurityModel) reposView() string {
	var b strings.Builder
	b.WriteString(ui.StyleTitle.Render("Repo access"))
	b.WriteString("\n")
	b.WriteString(faintLine(2, fmt.Sprintf("Repos follow this computer (%s) unless you set them.", config.CloudControlLabel(config.MachineCloudControl(m.settings)))))
	b.WriteString(m.errorLine())
	if len(m.repos) == 0 {
		b.WriteString("\n")
		b.WriteString(faintLine(4, "No registered repos."))
		b.WriteString(ui.ActionBarWidth(m.width, []string{"[esc] back"}))
		return b.String()
	}

	keyWidth := 0
	for _, repo := range m.repos {
		keyWidth = max(keyWidth, lipgloss.Width(m.markedRepoName(repo)))
	}
	group := ""
	for i, repo := range m.repos {
		if next := repoCloudGroup(repo); next != group {
			group = next
			b.WriteString("\n")
			b.WriteString(securityHeading.Render(group))
			b.WriteString("\n")
		}
		b.WriteString(ui.RenderFieldRow(i == m.repoCursor, padLabel(m.markedRepoName(repo), keyWidth)+m.repoValue(i)))
		b.WriteString("\n")
	}

	actions := []string{"[enter] change", "[o] change all of this owner"}
	if len(m.publicRepoTargets()) > 0 {
		b.WriteString("\n")
		b.WriteString(m.block().Render(ui.StyleStatusWarning.Render("Public repos can be read by anyone. Consider View only for them.")))
		b.WriteString("\n")
		actions = append(actions, "[p] public repos → View only")
	}
	b.WriteString(ui.ActionBarWidth(m.width, actions, []string{"[esc] back"}))
	return b.String()
}

func (m SecurityModel) fixView() string {
	repo := m.repos[m.fixRepo]
	stale, _ := m.staleMode()
	saved := config.CloudControlLabel(stale)
	machine := config.CloudControlLabel(config.MachineCloudControl(m.settings))

	var b strings.Builder
	b.WriteString(ui.StyleTitle.Render(repoName(repo) + " needs fixing"))
	b.WriteString("\n\n")
	b.WriteString(m.errorLine())
	b.WriteString(m.block().Render(fmt.Sprintf(
		"Its %s setting was saved for a different copy of this repo. Either the checkout moved, or this computer couldn't confirm the repo's GitHub identity. A setting like that can only lower access, so this repo has %s until you fix it.",
		saved, config.CloudControlLabel(m.repoMode(m.fixRepo)))))
	b.WriteString("\n\n")

	savedFor := "no checkout"
	if grants := m.staleGrants(); len(grants) > 0 && grants[0].Checkout != "" {
		savedFor = grants[0].Checkout
	}
	thisCopy := repo.Checkout
	if repo.IsIdVerified {
		thisCopy += ", verified on GitHub"
	}
	rows := []ui.KeyValue{{Key: "Saved for", Value: savedFor}, {Key: "This copy", Value: thisCopy}}
	b.WriteString(lipgloss.NewStyle().PaddingLeft(4).Render(strings.TrimSuffix(ui.RenderKeyValues(rows, ui.KeyColumnWidth(rows...)), "\n")))
	b.WriteString("\n\n")

	options := [fixOptionCount]string{
		fixSaveForThisCopy: "Save " + saved + " for this copy",
		fixChooseLevel:     "Choose a different level",
		fixFollowComputer:  "Remove it and follow this computer (" + machine + ")",
	}
	for i, option := range options {
		line := "  " + option
		if i == m.fixCursor {
			line = ui.StyleSelected.Render(ui.CursorChevron + " " + option)
		}
		b.WriteString(securityText.Render(line))
		b.WriteString("\n")
	}
	b.WriteString(ui.ActionBarWidth(m.width, []string{"[enter] choose", "[esc] cancel"}))
	return b.String()
}

func (m SecurityModel) confirmView(title, body string) string {
	return ui.StyleTitle.Render(title) + "\n\n" + m.block().Render(body) + "\n" +
		ui.ActionBarWidth(m.width, []string{"[y/enter] confirm", "[n/esc] cancel"})
}
