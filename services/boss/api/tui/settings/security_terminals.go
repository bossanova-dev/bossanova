package settings

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/bossalib/kit/config"
)

// terminalsChoice is one cloud_terminals option. stored is what settings.json
// keeps; any is the default, so choosing it clears the key.
type terminalsChoice struct {
	mode   config.CloudTerminalsMode
	stored string
	label  string
	detail string
}

var terminalsChoices = []terminalsChoice{
	{
		mode: config.CloudTerminalsAny, stored: "", label: "Any signed-in browser",
		detail: "Browsers signed in as you can watch plaintext terminals under Full access and View only.",
	},
	{
		mode: config.CloudTerminalsApproved, stored: string(config.CloudTerminalsApproved), label: "Approved devices only",
		detail: "This computer refuses plaintext terminals; only encrypted terminals from your approved devices open.",
	},
}

func (m SecurityModel) terminalsMode() config.CloudTerminalsMode {
	return config.ResolveCloudTerminals(m.settings.CloudTerminals)
}

func terminalsChoiceFor(mode config.CloudTerminalsMode) int {
	for i, choice := range terminalsChoices {
		if choice.mode == mode {
			return i
		}
	}
	return 0
}

func (m SecurityModel) openTerminalsPicker() SecurityModel {
	m.terminalsCursor = terminalsChoiceFor(m.terminalsMode())
	m.state = securityPickTerminals
	return m
}

func (m SecurityModel) updatePickTerminals(msg tea.KeyMsg) SecurityModel {
	switch msg.String() {
	case "esc":
		m.state = securityOverview
	case "up", "k":
		m.terminalsCursor = max(0, m.terminalsCursor-1)
	case "down", "j":
		m.terminalsCursor = min(len(terminalsChoices)-1, m.terminalsCursor+1)
	case "enter":
		stored := terminalsChoices[m.terminalsCursor].stored
		return m.persist(securityOverview, func(s *config.Settings) error {
			s.CloudTerminals = stored
			return nil
		})
	}
	return m
}

func (m SecurityModel) terminalsPickerView() string {
	current := m.terminalsMode()
	var b strings.Builder
	b.WriteString(ui.StyleTitle.Render("Which browsers can open terminals on this computer?"))
	b.WriteString("\n\n")
	for i, choice := range terminalsChoices {
		label := choice.label
		if choice.mode == current {
			label += ui.StyleSubtle.Render("  current")
		}
		line := "  " + label
		if i == m.terminalsCursor {
			line = ui.StyleSelected.Render(ui.CursorChevron+" "+choice.label) + strings.TrimPrefix(label, choice.label)
		}
		b.WriteString(securityText.Render(line))
		b.WriteString("\n")
	}
	b.WriteString("\n")
	b.WriteString(m.block().Render(ui.StyleSubtle.Render(terminalsChoices[m.terminalsCursor].detail)))
	b.WriteString("\n")
	b.WriteString(ui.ActionBarWidth(m.width, []string{"[enter] choose", "[esc] cancel"}))
	return b.String()
}
