package devicejoin

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
)

const (
	dialogOuterMargin      = 2
	dialogInnerPadX        = 2
	dialogInnerPadY        = 1
	dialogBorderCols       = 2
	dialogMaxBoxWidth      = 104
	dialogMinConstrained   = 20
	dialogTitleText        = "Approve a new device?"
	dialogHostedServiceMsg = "Hosted services require out-of-band verification in Settings › Security & access."
)

func (m Model) View() tea.View {
	if m.request == nil {
		content := m.renderBox(
			ui.StyleEmphasis.Render(dialogTitleText) + "\n\n" +
				ui.StyleSubtle.Render("No pending device join request."),
		)
		return tea.NewView(content + "\n" + ui.ActionBarWidth(m.width, []string{"[enter/esc] close"}))
	}

	innerWidth := m.innerContentWidth()
	var sections []string
	sections = append(sections, ui.StyleEmphasis.Render(dialogTitleText))
	sections = append(sections, m.renderDetails(innerWidth))
	if body := m.renderPhaseBody(innerWidth); body != "" {
		sections = append(sections, body)
	}
	if buttons := m.renderButtons(); buttons != "" {
		sections = append(sections, buttons)
	}

	content := m.renderBox(strings.Join(sections, "\n\n"))
	if bar := m.renderActionBar(); bar != "" {
		return tea.NewView(content + "\n" + bar)
	}
	return tea.NewView(content)
}

func (m Model) boxWidth() int {
	if m.width <= 0 {
		return 0
	}
	avail := m.width - dialogOuterMargin*2
	if avail < dialogMinConstrained {
		return max(m.width, 1)
	}
	return min(avail, dialogMaxBoxWidth)
}

func (m Model) innerContentWidth() int {
	bw := m.boxWidth()
	if bw <= 0 {
		return 0
	}
	frame := dialogBorderCols + dialogInnerPadX*2
	if bw <= frame {
		return 0
	}
	return bw - frame
}

func (m Model) renderBox(body string) string {
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(ui.ColorSelected).
		Padding(dialogInnerPadY, dialogInnerPadX)
	if bw := m.boxWidth(); bw > 0 {
		box = box.Width(bw)
	}
	outer := lipgloss.NewStyle().Padding(0, dialogOuterMargin)
	return outer.Render(box.Render(body))
}

func (m Model) renderDetails(innerWidth int) string {
	label, kind := m.resolvedDeviceInfo()
	rows := []ui.KeyValue{
		{Key: "Who", Value: m.whoDisplay()},
		{Key: "Device", Value: fmt.Sprintf("%s (%s)", label, ui.JoinDeviceKindLabel(kind))},
		{Key: "Where", Value: ui.FormatJoinLocationWithPrefix(m.request.GetRequesterLocation())},
	}
	if m.request.GetExpiresAt() != nil {
		rows = append(rows, ui.KeyValue{
			Key:   "Expires",
			Value: ui.JoinCountdown(m.request, m.currentTime()),
		})
	}

	keyWidth := ui.KeyColumnWidth(rows...)
	keyStyle := lipgloss.NewStyle().Foreground(ui.ColorMuted)
	lines := make([]string, 0, len(rows)+1)
	for _, row := range rows {
		line := ui.KeyValueLine(row.Key, row.Value, keyWidth, innerWidth)
		prefix := ui.PadKey(row.Key, keyWidth)
		if rest, ok := strings.CutPrefix(line, prefix); ok {
			line = keyStyle.Render(prefix) + rest
		}
		lines = append(lines, line)
	}
	if m.request.GetIsOtherUser() {
		note := ui.FormatJoinOwnerNote("")
		if innerWidth > 0 {
			note = lipgloss.Wrap(note, innerWidth, "")
		}
		lines = append(lines, ui.StyleSubtle.Render(note))
	}
	return strings.Join(lines, "\n")
}

func (m Model) resolvedDeviceInfo() (string, deviceroster.DeviceKind) {
	label, kind := m.deviceLabel, m.deviceKind
	if label == "" {
		label, kind = ui.JoinDeviceInfo(m.request)
	}
	return label, kind
}

func (m Model) whoDisplay() string {
	if name := ui.FormatJoinRequester(m.request); name != "" {
		return name
	}
	if m.request.GetIsOtherUser() {
		return "Organization member"
	}
	return "You"
}

func (m Model) renderPhaseBody(innerWidth int) string {
	wrap := func(text string) string {
		if innerWidth > 0 {
			return lipgloss.Wrap(text, innerWidth, "")
		}
		return text
	}
	switch m.phase {
	case phasePrompt:
		return ui.StyleSubtle.Render(wrap("Choose Show code to get a 6-digit comparison code."))
	case phaseWaiting:
		return ui.StyleSubtle.Render("Getting the code…")
	case phaseReady:
		if m.isHostedService() {
			return ui.StyleSubtle.Render(wrap(dialogHostedServiceMsg))
		}
		label, _ := m.resolvedDeviceInfo()
		codeLine := lipgloss.NewStyle().PaddingLeft(2).Render(ui.StyleEmphasis.Render(ui.FormatJoinCode(m.code)))
		prompt := wrap(fmt.Sprintf("Check that %s shows the same code.", label))
		return codeLine + "\n" + prompt
	case phaseApproving:
		return ui.StyleSubtle.Render("Approving…")
	case phaseDenying:
		return ui.StyleSubtle.Render("Denying…")
	case phaseApproved:
		return ui.StyleStatusSuccess.Render(wrap(m.approvedMessage()))
	case phaseDenied:
		return ui.StyleSubtle.Render("Denied.")
	case phaseClaimed:
		return ui.StyleStatusWarning.Render(wrap("Another device is handling this request."))
	case phaseFailed:
		return ui.StyleStatusDanger.Render(wrap(m.failedMessage()))
	}
	return ""
}

func (m Model) renderButtons() string {
	if m.phase != phasePrompt && m.phase != phaseWaiting && m.phase != phaseReady {
		return ""
	}
	primaryLabel := "Approve"
	primaryAccent := m.phase == phaseReady
	switch {
	case m.isHostedService():
		primaryLabel = "Open in Security"
		primaryAccent = true
	case m.phase == phasePrompt:
		primaryLabel = "Show code"
		primaryAccent = true
	}
	buttons := []ui.Button{
		{Label: primaryLabel, Primary: primaryAccent},
		{Label: "Deny"},
		{Label: "Later"},
	}
	return ui.RenderButtonRow(buttons, m.cursor)
}

func (m Model) renderActionBar() string {
	switch m.phase {
	case phasePrompt, phaseWaiting, phaseReady:
		return ui.ActionBarWidth(m.width, []string{"[←/→] move", "[enter] choose", "[esc] later"})
	case phaseApproving, phaseDenying:
		return ""
	case phaseApproved, phaseDenied, phaseClaimed, phaseFailed:
		return ui.ActionBarWidth(m.width, []string{"[enter/esc] close"})
	}
	return ui.ActionBarWidth(m.width, []string{"[enter/esc] close"})
}
