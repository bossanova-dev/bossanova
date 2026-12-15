package recoveryprompt

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/recoveryflow"
)

const (
	dialogOuterMargin = 2
	dialogInnerPadX   = 2
	dialogInnerPadY   = 1
	dialogBorderCols  = 2
	dialogMaxBoxWidth = 88
	dialogMinWidth    = 20
	dialogTitle       = "Set up a recovery phrase"
	offerText         = "If you lose every device, a recovery phrase is the only way back into your encrypted sessions. It takes a minute."
	showText          = "Write this phrase down and keep it somewhere safe, away from your devices. Anyone with it can add a device. It is shown only once."
	laterText         = "Choose Later to skip for now; you will be asked again next time. You can also run " + recoveryflow.SetupCommand + "."
	doneText          = "Recovery phrase set. Keep it safe; you need it only if you lose every device."
)

func (m Model) View() tea.View {
	inner := m.innerWidth()
	wrap := func(text string) string {
		if inner > 0 {
			return lipgloss.Wrap(text, inner, "")
		}
		return text
	}
	sections := []string{ui.StyleEmphasis.Render(dialogTitle)}
	switch m.phase {
	case phaseOffer:
		sections = append(sections, wrap(offerText), ui.StyleSubtle.Render(wrap(laterText)),
			ui.RenderButtonRow([]ui.Button{{Label: "Set up now", Primary: true}, {Label: "Later"}}, m.cursor))
	case phaseShow:
		sections = append(sections, wrap(showText),
			lipgloss.NewStyle().PaddingLeft(2).Render(ui.StyleEmphasis.Render(m.phrase.Text())),
			wrap("Type the last group to confirm you saved it."), m.input.View())
		if m.errText != "" {
			sections = append(sections, ui.StyleStatusDanger.Render(wrap(m.errText)))
		}
	case phaseSaving:
		sections = append(sections, ui.StyleSubtle.Render("Saving…"))
	case phaseDone:
		sections = append(sections, ui.StyleStatusSuccess.Render(wrap(doneText)))
	case phaseFailed:
		sections = append(sections, ui.StyleStatusDanger.Render(wrap(m.errText)), ui.StyleSubtle.Render(wrap(laterText)))
	}
	content := m.renderBox(strings.Join(sections, "\n\n"))
	if bar := m.actionBar(); bar != "" {
		content += "\n" + bar
	}
	return tea.NewView(content)
}

func (m Model) actionBar() string {
	switch m.phase {
	case phaseOffer:
		return ui.ActionBarWidth(m.width, []string{"[←/→] move", "[enter] choose", "[esc] later"})
	case phaseShow:
		return ui.ActionBarWidth(m.width, []string{"[enter] confirm", "[esc] later"})
	case phaseSaving:
		return ""
	case phaseDone, phaseFailed:
		return ui.ActionBarWidth(m.width, []string{"[enter/esc] close"})
	}
	return ""
}

func (m Model) boxWidth() int {
	if m.width <= 0 {
		return 0
	}
	avail := m.width - dialogOuterMargin*2
	if avail < dialogMinWidth {
		return max(m.width, 1)
	}
	return min(avail, dialogMaxBoxWidth)
}

func (m Model) innerWidth() int {
	frame := dialogBorderCols + dialogInnerPadX*2
	if bw := m.boxWidth(); bw > frame {
		return bw - frame
	}
	return 0
}

func (m Model) renderBox(body string) string {
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(ui.ColorSelected).
		Padding(dialogInnerPadY, dialogInnerPadX)
	if bw := m.boxWidth(); bw > 0 {
		box = box.Width(bw)
	}
	return lipgloss.NewStyle().Padding(0, dialogOuterMargin).Render(box.Render(body))
}
