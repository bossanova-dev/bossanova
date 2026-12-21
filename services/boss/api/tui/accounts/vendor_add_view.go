package accounts

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/recurser/boss/api/tui/ui"
)

// vendorUnsupportedText is shown instead of the form when the running daemon
// cannot add a key to a pool by name. Sending the request anyway would be
// refused as an unreadable credential, so the form never opens.
const vendorUnsupportedText = "The running bossd cannot add a key to a vendor pool by name, so nothing was asked for or sent. " +
	"Upgrade bossd to match this boss and restart it, then try again."

// vendorCustomHint explains what a custom pool needs, shown on the custom row.
const vendorCustomHint = "you name the pool and give its endpoint and a model"

func vendorPad(text string, width int) string {
	s := lipgloss.NewStyle().Padding(0, 2)
	if width > s.GetHorizontalPadding() {
		s = s.Width(width)
	}
	return s.Render(text)
}

func vendorMuted(text string, width int) string {
	s := lipgloss.NewStyle().Padding(0, 2).Foreground(ui.ColorMuted)
	if width > s.GetHorizontalPadding() {
		s = s.Width(width)
	}
	return s.Render(text)
}

// view renders the current step. It is built only from choices and the masked
// input; the key is never a model field, and the input shows bullets.
func (v vendorAdd) view() string {
	var b strings.Builder
	b.WriteString(lipgloss.NewStyle().Padding(0, 2).Bold(true).Render("Add a vendor account"))
	b.WriteString("\n\n")
	b.WriteString(v.body())
	b.WriteString("\n")
	b.WriteString(v.actionBar())
	return b.String()
}

func (v vendorAdd) body() string {
	switch v.step {
	case vendorStepLoading:
		return vendorMuted("Checking the daemon…", v.width) + "\n"
	case vendorStepUnsupported:
		return vendorPad(vendorUnsupportedText, v.width) + "\n"
	case vendorStepLoadFailed:
		return ui.RenderError(ui.RPCErrorMessage(v.loadErr), v.width) + "\n"
	case vendorStepTarget:
		return v.targetBody()
	case vendorStepField:
		return v.fieldBody()
	case vendorStepLabel:
		return v.summaryBody() + vendorPad("Label for this account (blank uses "+v.choices.defaultLabel()+"):", v.width) + "\n" + v.inputBody()
	case vendorStepKey:
		return v.summaryBody() + vendorPad("API key (hidden as you type):", v.width) + "\n" + v.inputBody()
	case vendorStepSubmitting:
		return v.summaryBody() + vendorMuted("Checking the key against "+v.choices.endpoint()+"…", v.width) + "\n"
	case vendorStepResult:
		return v.resultBody()
	default:
		return ""
	}
}

func (v vendorAdd) targetBody() string {
	var b strings.Builder
	b.WriteString(vendorMuted("Where does the key go?", v.width))
	b.WriteString("\n")
	heading := ""
	for i, t := range v.targets {
		h := "Add to an existing pool"
		if t.kind == vendorTargetPreset {
			h = "Start a new pool"
		}
		if h != heading {
			heading = h
			b.WriteString(vendorMuted(h, v.width))
			b.WriteString("\n")
		}
		cursor := "  "
		line := t.row()
		if i == v.cursor {
			cursor = ui.CursorChevron + " "
			line = ui.StyleSelected.Render(line)
		}
		b.WriteString(lipgloss.NewStyle().Padding(0, 2).Render(cursor + line))
		b.WriteString("\n")
	}
	return b.String()
}

// row is the target's line in the chooser. A pool shows its key count and
// health; a preset names the pool it would start.
func (t vendorTarget) row() string {
	if t.kind == vendorTargetPool {
		noun := "keys"
		if t.pool.Keys == 1 {
			noun = "key"
		}
		return fmt.Sprintf("%s  %d %s, %s", t.pool.Name, t.pool.Keys, noun, t.pool.Health)
	}
	if t.isCustom() {
		return t.preset.Title + "  " + vendorCustomHint
	}
	return t.preset.Title
}

// summaryBody says where the key is going, so the label and key steps are not
// asked blind. It holds no secret.
func (v vendorAdd) summaryBody() string {
	c := v.choices
	var lines []string
	if c.joins != nil {
		lines = append(lines, fmt.Sprintf("Adding a key to pool %s (%s)", c.poolName(), c.endpoint()))
	} else {
		lines = append(lines, fmt.Sprintf("Starting new pool %s (%s)", c.poolName(), c.endpoint()))
		if c.model != "" {
			lines = append(lines, "Model "+c.model)
		}
	}
	if c.label != "" {
		lines = append(lines, "Account label "+c.label)
	}
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(vendorMuted(l, v.width))
		b.WriteString("\n")
	}
	b.WriteString("\n")
	return b.String()
}

func (v vendorAdd) inputBody() string {
	var b strings.Builder
	b.WriteString(ui.RenderFieldRow(true, v.input.View()))
	b.WriteString("\n")
	if v.inputErr != "" {
		b.WriteString(lipgloss.NewStyle().Padding(0, 2).Foreground(ui.ColorDanger).Render(v.inputErr))
		b.WriteString("\n")
	}
	return b.String()
}

func (v vendorAdd) fieldBody() string {
	field := v.currentField()
	prompt := vendorFieldPrompt(field)
	if field != vendorFieldModelPick {
		return v.fieldContext() + vendorPad(prompt, v.width) + "\n" + v.inputBody()
	}
	var b strings.Builder
	b.WriteString(v.fieldContext())
	b.WriteString(vendorPad(prompt, v.width))
	b.WriteString("\n")
	for i, option := range v.modelOptions() {
		cursor := "  "
		line := option
		if i == v.modelCursor {
			cursor = ui.CursorChevron + " "
			line = ui.StyleSelected.Render(line)
		}
		b.WriteString(lipgloss.NewStyle().Padding(0, 2).Render(cursor + line))
		b.WriteString("\n")
	}
	return b.String()
}

// fieldContext repeats what the user already gave, so each custom field is
// asked in context.
func (v vendorAdd) fieldContext() string {
	c := v.choices
	var lines []string
	if c.target.isCustom() {
		lines = append(lines, "Custom pool")
	} else {
		lines = append(lines, "New pool "+c.target.preset.Name+" ("+c.target.preset.Title+")")
	}
	if c.name != "" {
		lines = append(lines, "Pool name "+c.name)
	}
	if c.baseURL != "" {
		lines = append(lines, "Base URL "+c.baseURL)
	}
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(vendorMuted(l, v.width))
		b.WriteString("\n")
	}
	b.WriteString("\n")
	return b.String()
}

func vendorFieldPrompt(f vendorField) string {
	switch f {
	case vendorFieldPoolName:
		return "Pool name (1-32 lowercase letters, digits, - or _):"
	case vendorFieldBaseURL:
		return "Base URL of the Anthropic-compatible endpoint:"
	case vendorFieldModelPick:
		return "Which model?"
	case vendorFieldModelText:
		return "Model id:"
	default:
		return ""
	}
}

// resultBody is the add-time check's outcome: the new account and its pool on
// success, the daemon's refusal text on failure.
func (v vendorAdd) resultBody() string {
	if v.failure != "" {
		return ui.RenderError(v.failure, v.width) + "\n" +
			vendorPad("Nothing was stored.", v.width) + "\n"
	}
	label := v.choices.label
	if v.added.GetLabel() != "" {
		label = v.added.GetLabel()
	}
	pool := v.choices.poolName()
	if n := v.added.GetUpstreamName(); n != "" {
		pool = n
	}
	endpoint := v.added.GetUpstreamBaseUrl()
	if endpoint == "" {
		endpoint = v.choices.endpoint()
	}
	keys := v.choices.keysAfterAdd()
	noun := "keys"
	if keys == 1 {
		noun = "key"
	}
	var b strings.Builder
	b.WriteString(vendorPad(ui.StyleStatusSuccess.Render(fmt.Sprintf("Added account %s to pool %s.", label, pool)), v.width))
	b.WriteString("\n")
	b.WriteString(vendorMuted(fmt.Sprintf("%s accepted the key. The pool now has %d %s.", endpoint, keys, noun), v.width))
	b.WriteString("\n")
	return b.String()
}

func (v vendorAdd) actionBar() string {
	switch v.step {
	case vendorStepLoading, vendorStepSubmitting:
		return ui.ActionBarWidth(v.width, []string{"working…"}, []string{"[esc] cancel"})
	case vendorStepUnsupported, vendorStepLoadFailed:
		return ui.ActionBarWidth(v.width, []string{"[esc] back"})
	case vendorStepTarget, vendorStepField:
		if v.step == vendorStepField && v.currentField() != vendorFieldModelPick {
			return ui.ActionBarWidth(v.width, []string{"[enter] next"}, []string{"[esc] cancel"})
		}
		return ui.ActionBarWidth(v.width, []string{"[enter] choose"}, []string{"[esc] cancel"})
	case vendorStepLabel:
		return ui.ActionBarWidth(v.width, []string{"[enter] next"}, []string{"[esc] cancel"})
	case vendorStepKey:
		return ui.ActionBarWidth(v.width, []string{"[enter] add"}, []string{"[esc] cancel"})
	case vendorStepResult:
		if v.failure != "" {
			return ui.ActionBarWidth(v.width, []string{"[enter] try again"}, []string{"[esc] back"})
		}
		return ui.ActionBarWidth(v.width, []string{"[enter] done"})
	default:
		return ""
	}
}
