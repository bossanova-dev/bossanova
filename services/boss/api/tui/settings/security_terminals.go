package settings

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/bossalib/kit/config"
)

const encryptionOffWarning = "Cloud clients without encryption keys can read and type into this computer's terminals."

type encryptionChoice struct {
	required bool
	label    string
	detail   string
	warning  bool
}

var encryptionChoices = []encryptionChoice{
	{
		required: true,
		label:    "On",
		detail:   "Cloud clients need encryption keys to read or type into this computer's terminals and sessions.",
	},
	{
		required: false,
		label:    "Off",
		detail:   encryptionOffWarning,
		warning:  true,
	},
}

func (m SecurityModel) encryptionRequired() bool {
	return config.ResolveEncryptionRequired(m.settings)
}

func encryptionChoiceFor(required bool) int {
	for i, choice := range encryptionChoices {
		if choice.required == required {
			return i
		}
	}
	return 0
}

func (m SecurityModel) openEncryptionPicker() SecurityModel {
	m.encryptionCursor = encryptionChoiceFor(m.encryptionRequired())
	m.state = securityPickEncryption
	return m
}

func (m SecurityModel) updatePickEncryption(msg tea.KeyMsg) SecurityModel {
	switch msg.String() {
	case "esc":
		m.state = securityOverview
	case "up", "k":
		m.encryptionCursor = max(0, m.encryptionCursor-1)
	case "down", "j":
		m.encryptionCursor = min(len(encryptionChoices)-1, m.encryptionCursor+1)
	case "enter":
		required := encryptionChoices[m.encryptionCursor].required
		return m.persist(securityOverview, func(s *config.Settings) error {
			config.SetEncryptionRequired(s, required)
			return nil
		})
	}
	return m
}

func (m SecurityModel) encryptionPickerView() string {
	current := m.encryptionRequired()
	var b strings.Builder
	b.WriteString(ui.StyleTitle.Render("Encryption required"))
	b.WriteString("\n\n")
	for i, choice := range encryptionChoices {
		label := choice.label
		if choice.required == current {
			label += ui.StyleSubtle.Render("  current")
		}
		line := "  " + label
		if i == m.encryptionCursor {
			line = ui.StyleSelected.Render(ui.CursorChevron+" "+choice.label) + strings.TrimPrefix(label, choice.label)
		}
		b.WriteString(securityText.Render(line))
		b.WriteString("\n")
	}
	b.WriteString("\n")
	focused := encryptionChoices[m.encryptionCursor]
	detailStyle := ui.StyleSubtle
	if focused.warning {
		detailStyle = ui.StyleStatusWarning
	}
	b.WriteString(m.block().Render(detailStyle.Render(focused.detail)))
	b.WriteString("\n")
	b.WriteString(ui.ActionBarWidth(m.width, []string{"[enter] choose", "[esc] cancel"}))
	return b.String()
}
