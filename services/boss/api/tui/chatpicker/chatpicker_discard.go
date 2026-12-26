package chatpicker

// The second question an archive asks when it would delete files that exist
// nowhere else (BOS-3090). The daemon decides that: the first request archives
// nothing and says what is at risk, and only "y" sends it again with consent.

import (
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/recurser/boss/api/tui/ui"
)

const discardActionBar = "[y] archive anyway  [enter/n] keep session"

// discardQuestion is the warning and its keys, wrapped to the terminal.
func (m Model) discardQuestion() string {
	style := lipgloss.NewStyle().Padding(0, 2).Foreground(ui.ColorDanger)
	if m.width > style.GetHorizontalPadding() {
		style = style.Width(m.width)
	}
	var b strings.Builder
	b.WriteString("\n")
	b.WriteString(style.Render(m.discardWarning))
	b.WriteString("\n")
	b.WriteString(ui.StyleActionBar.Render(discardActionBar))
	return b.String()
}
