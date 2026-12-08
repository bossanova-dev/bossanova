package settings

import (
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/recurser/boss/api/tui/ui"
)

func (m SecurityModel) deviceValue(row deviceRow) string {
	if row.join == nil {
		return ui.StyleStatusSuccess.Render("●") + " Approved"
	}
	return ui.StyleStatusWarning.Render("●") + " Asking to join · expires in " + countdown(row.join, time.Now())
}

// devicesSection is the overview's Devices heading, its explainer and either
// the rendered rows or the line saying why there are none.
func (m SecurityModel) devicesSection(rows string) string {
	if m.devicesStatus == devicesHidden {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n")
	b.WriteString(securityHeading.Render("Devices"))
	b.WriteString("\n")
	b.WriteString(faintLine(2, "Browsers and computers that can open your encrypted sessions."))
	switch m.devicesStatus {
	case devicesLoading:
		b.WriteString(faintLine(4, "Loading devices…"))
	case devicesNeedCloud:
		b.WriteString(faintLine(4, "Devices need Bossanova Cloud. Sign in to approve browsers."))
	case devicesFailed:
		b.WriteString(ui.RenderError(ui.RPCErrorMessage(m.devicesErr), m.width))
		b.WriteString("\n")
	default:
		if rows == "" {
			b.WriteString(faintLine(4, "No approved devices yet."))
		}
		b.WriteString(rows)
	}
	if m.notice != "" {
		b.WriteString(faintLine(4, m.notice))
	}
	return b.String()
}

func (m SecurityModel) approveView() string {
	a := m.approval
	var b strings.Builder
	b.WriteString(ui.StyleTitle.Render("Approve " + a.name + "?"))
	b.WriteString("\n\n")
	b.WriteString(m.block().Render("A browser signed in as you wants to open your encrypted sessions.\nExpires in " + countdown(a.join, time.Now())))
	b.WriteString("\n\n")

	switch a.phase {
	case approvalWaiting:
		b.WriteString(m.block().Render(ui.StyleSubtle.Render("Waiting for the browser to respond. Keep its Approve this browser page open…")))
		b.WriteString("\n")
		b.WriteString(ui.ActionBarWidth(m.width, []string{"[esc] decide later"}))
		return b.String()
	case approvalFailed:
		b.WriteString(ui.RenderError(ui.RPCErrorMessage(a.err), m.width))
		b.WriteString("\n")
		b.WriteString(ui.ActionBarWidth(m.width, []string{"[esc] back"}))
		return b.String()
	default: // the code is shown while comparing and confirming
	}

	b.WriteString(m.block().Render("Check that browser shows this code:"))
	b.WriteString("\n\n")
	b.WriteString(lipgloss.NewStyle().PaddingLeft(8).Render(ui.StyleEmphasis.Render(a.code[:3] + " " + a.code[3:])))
	b.WriteString("\n\n")
	b.WriteString(m.block().Render("Approve only if the codes match exactly. If they don't, someone else made this request. Deny it."))
	b.WriteString("\n\n")
	if a.phase == approvalConfirming {
		b.WriteString(m.block().Render(ui.StyleSubtle.Render("Approving…")))
		b.WriteString("\n")
		return b.String()
	}
	options := [approveOptionCount]string{
		approveCodesMatch:  "The codes match, approve",
		approveDeny:        "Deny",
		approveDecideLater: "Decide later",
	}
	for i, option := range options {
		line := "  " + option
		if i == a.cursor {
			line = ui.StyleSelected.Render(ui.CursorChevron + " " + option)
		}
		b.WriteString(securityText.Render(line))
		b.WriteString("\n")
	}
	b.WriteString(ui.ActionBarWidth(m.width, []string{"[enter] choose", "[esc] decide later"}))
	return b.String()
}
