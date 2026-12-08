package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/recurser/bossalib/kit/config"
)

// CloudAccessInherit is the stored repo choice that removes the repo's own
// level, so the repo follows this computer.
const CloudAccessInherit = "default"

// CloudAccessChoice is one row of the picker. Mode is the stored value
// config.SetRepoCloudControl and Settings.CloudControl accept.
type CloudAccessChoice struct {
	Mode         string
	Label        string
	Value        string // right-hand text; the inherit row shows the computer's level
	Detail       string
	StopsHeader  string
	StopsWorking []string
}

type cloudAccessExplainer struct {
	detail      string
	stopsHeader string
	stops       []string
}

var cloudAccessExplainers = map[config.CloudControlMode]cloudAccessExplainer{
	config.CloudControlFull: {
		detail: "The cloud can start sessions, type into terminals, run crons and hosted MCP tools here. Anyone who can sign in as you can do the same.",
	},
	config.CloudControlSigned: {
		detail:      "The cloud can do everything Full access allows, but this computer runs a command only if one of your approved devices signed it. A stolen login or a compromised bossanova.dev can't drive agents here.",
		stopsHeader: "Stops working, unless a repo has Full access of its own:",
		stops: []string{
			"cloud crons and triggers",
			"hosted MCP tools that change things",
			"broadcasts and account sync from your other computers",
			"boss commands from computers that aren't approved",
		},
	},
	config.CloudControlReadOnly: {
		detail:      "The cloud can watch sessions, terminals and transcripts but can't change anything on this computer.",
		stopsHeader: "Stops working:",
		stops: []string{
			"starting or steering sessions, and typing into terminals",
			"crons, triggers and hosted MCP changes",
			"edits to repos, accounts, notes and callbacks",
		},
	},
	config.CloudControlPrivate: {
		detail:      "The cloud sees session names and status only. Terminals, transcripts, notes, cron prompts and callback prompts stay on this computer, except encrypted terminals opened from your approved devices.",
		stopsHeader: "Stops working, as well as everything View only stops:",
		stops: []string{
			"terminals, except encrypted ones from approved devices",
			"transcripts and notes",
			"the cron and callback listings",
		},
	},
}

func cloudAccessChoice(mode config.CloudControlMode) CloudAccessChoice {
	explainer := cloudAccessExplainers[mode]
	return CloudAccessChoice{
		Mode:         string(mode),
		Label:        config.CloudControlLabel(mode),
		Detail:       explainer.detail,
		StopsHeader:  explainer.stopsHeader,
		StopsWorking: explainer.stops,
	}
}

// CloudAccessGrantsFull reports whether choosing mode leaves the target with
// Full access: Full access itself, or Same as this computer while this
// computer has Full access. Every host confirms such a choice before saving.
func CloudAccessGrantsFull(mode string, machine config.CloudControlMode) bool {
	return mode == string(config.CloudControlFull) || mode == CloudAccessInherit && machine == config.CloudControlFull
}

// CloudAccessPicker chooses one cloud access level. Choosing Full access is
// not confirmed here; the host screen confirms it so every host shares one
// confirmation.
type CloudAccessPicker struct {
	Title   string
	Choices []CloudAccessChoice
	Current string
	Cursor  int
	Note    string
	Open    bool
}

// NewCloudAccessPicker lists the levels from most to least access with the
// cursor on current. A non-empty inherit is this computer's mode, and adds a
// first "Same as this computer" row for repo pickers.
func NewCloudAccessPicker(title, current string, inherit config.CloudControlMode) CloudAccessPicker {
	p := CloudAccessPicker{Title: title, Current: current, Open: true}
	if inherit != "" {
		row := cloudAccessChoice(inherit)
		row.Mode = CloudAccessInherit
		row.Label = "Same as this computer"
		row.Value = config.CloudControlLabel(inherit)
		p.Choices = append(p.Choices, row)
	}
	for _, mode := range config.CloudControlModesByAccess {
		p.Choices = append(p.Choices, cloudAccessChoice(mode))
	}
	for i, choice := range p.Choices {
		if choice.Mode == current {
			p.Cursor = i
		}
	}
	return p
}

// Update moves the cursor, picks the focused choice on enter and closes
// without a pick on esc.
func (p CloudAccessPicker) Update(msg tea.KeyMsg) (next CloudAccessPicker, picked string, chosen bool) {
	switch msg.String() {
	case "up", "k":
		p.Cursor = max(0, p.Cursor-1)
	case "down", "j":
		p.Cursor = min(len(p.Choices)-1, p.Cursor+1)
	case "enter":
		p.Open = false
		return p, p.Choices[p.Cursor].Mode, true
	case "esc":
		p.Open = false
	}
	return p, "", false
}

func (p CloudAccessPicker) View(width int) string {
	var b strings.Builder
	b.WriteString(StyleTitle.Render(p.Title))
	b.WriteString("\n\n")

	labelWidth := 0
	for _, choice := range p.Choices {
		labelWidth = max(labelWidth, lipgloss.Width(choice.Label))
	}
	row := lipgloss.NewStyle().Padding(0, 2)
	for i, choice := range p.Choices {
		cursor := "  "
		if i == p.Cursor {
			cursor = CursorChevron + " "
		}
		line := cursor + choice.Label
		if i == p.Cursor {
			line = StyleSelected.Render(line)
		}
		var suffix []string
		if choice.Value != "" {
			suffix = append(suffix, choice.Value)
		}
		if choice.Mode == p.Current {
			suffix = append(suffix, "current")
		}
		if len(suffix) > 0 {
			line += strings.Repeat(" ", labelWidth-lipgloss.Width(choice.Label)+4) + StyleSubtle.Render(strings.Join(suffix, " · "))
		}
		b.WriteString(row.Render(line))
		b.WriteString("\n")
	}

	focused := p.Choices[p.Cursor]
	panel := lipgloss.NewStyle().Padding(0, 2)
	if width > 0 {
		panel = panel.Width(width)
	}
	b.WriteString("\n")
	b.WriteString(panel.Render(StyleEmphasis.Render(focused.Label) + "\n" + focused.Detail))
	b.WriteString("\n")
	if len(focused.StopsWorking) > 0 {
		b.WriteString("\n")
		b.WriteString(panel.Render(StyleStatusWarning.Render(focused.StopsHeader)))
		b.WriteString("\n")
		for _, item := range focused.StopsWorking {
			b.WriteString(panel.Render("  · " + item))
			b.WriteString("\n")
		}
	}
	if p.Note != "" {
		b.WriteString("\n")
		b.WriteString(panel.Render(StyleSubtle.Render(p.Note)))
		b.WriteString("\n")
	}
	b.WriteString(ActionBarWidth(width, []string{"[enter] choose", "[esc] cancel"}))
	return b.String()
}
