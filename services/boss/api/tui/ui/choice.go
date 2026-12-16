package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// ChoiceOption describes one selectable branch of a ChoicePrompt.
// Key is the keystroke that selects the branch (e.g. "t" or "e"),
// Label is the short action-bar label (e.g. "this machine"), and
// Action is a self-contained command callback returning a tea.Msg.
type ChoiceOption struct {
	Key    string
	Label  string
	Action func() tea.Msg
}

// ChoicePrompt is a value-safe one-shot multi-choice prompt. Like
// ConfirmPrompt, it holds no pointer into any model: each option's Action
// captures its client, ctx, and ids by value and returns a tea.Msg, so the
// prompt is safe to copy with the model.
type ChoicePrompt struct {
	Active  bool
	Prompt  string
	Options []ChoiceOption
}

func NewChoicePrompt(prompt string, options ...ChoiceOption) ChoicePrompt {
	opts := make([]ChoiceOption, len(options))
	copy(opts, options)
	return ChoicePrompt{
		Active:  true,
		Prompt:  prompt,
		Options: opts,
	}
}

// Update applies a key press to the prompt. Matching an option clears the
// prompt and returns a command invoking that option's action; "n", "N", or
// "esc" clears the prompt without running any action; other keys leave the
// prompt active.
func (c ChoicePrompt) Update(msg tea.KeyMsg) (ChoicePrompt, tea.Cmd) {
	if !c.Active {
		return c, nil
	}
	key := msg.String()
	switch key {
	case "n", "N", "esc":
		return ChoicePrompt{}, nil
	}
	for _, opt := range c.Options {
		if opt.Key != "" && strings.EqualFold(key, opt.Key) {
			action := opt.Action
			c = ChoicePrompt{}
			if action != nil {
				return c, func() tea.Msg { return action() }
			}
			return c, nil
		}
	}
	return c, nil
}

// Footer renders the active danger-styled prompt plus an action bar listing
// each choice as `[<key>] <label>` followed by `[n/esc] cancel`. The prompt
// and action bar wrap cleanly to width when width > 0; width == 0 falls back
// to unconstrained rendering.
func (c ChoicePrompt) Footer(width int) string {
	style := lipgloss.NewStyle().Padding(0, 2).Foreground(ColorDanger)
	if width > 0 {
		style = style.Width(width)
	}
	parts := make([]string, 0, len(c.Options)+1)
	for _, opt := range c.Options {
		if opt.Label == "" {
			parts = append(parts, fmt.Sprintf("[%s]", opt.Key))
			continue
		}
		parts = append(parts, fmt.Sprintf("[%s] %s", opt.Key, opt.Label))
	}
	parts = append(parts, "[n/esc] cancel")
	return style.Render(c.Prompt) + "\n" + StyleActionBar.Render(wrapChoiceBar(width, parts))
}

func wrapChoiceBar(width int, parts []string) string {
	const sep = "  "
	if width <= 0 {
		return strings.Join(parts, sep)
	}
	textWidth := width - StyleActionBar.GetHorizontalPadding()
	if textWidth <= 0 {
		return strings.Join(parts, sep)
	}
	var lines []string
	line := parts[0]
	for _, part := range parts[1:] {
		if candidate := line + sep + part; ansi.StringWidth(candidate) <= textWidth {
			line = candidate
			continue
		}
		lines = append(lines, line)
		line = part
	}
	lines = append(lines, line)
	return strings.Join(lines, "\n")
}
