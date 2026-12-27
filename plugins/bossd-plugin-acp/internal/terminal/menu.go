package terminal

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/recurser/bossd-plugin-acp/internal/state"
)

const ownAnswer = "Type your own answer"

// menu is a question on screen.
type menu struct {
	code   string
	q      state.Question
	reply  chan<- state.Answer
	at     int
	ticked []bool
	// words are the person's own, typed when isTyping.
	words    composer
	isTyping bool
	// line is an answer line being entered, from its "#".
	line    composer
	hasLine bool
	problem string
}

func newMenu(code string, q state.Question, reply chan<- state.Answer) *menu {
	m := &menu{code: code, q: q, reply: reply, ticked: make([]bool, len(q.Options))}
	m.isTyping = len(q.Options) == 0
	return m
}

// rowCount counts the options and the row for the person's own words.
func (m *menu) rowCount() int {
	if m.q.HasFreeText {
		return len(m.q.Options) + 1
	}
	return len(m.q.Options)
}

// key handles a key press and reports whether the question is now answered.
func (m *menu) key(key, text string) bool {
	m.problem = ""
	switch {
	case m.hasLine:
		return m.keyInLine(key, text)
	case text == "#" && m.words.String() == "":
		m.hasLine = true
		m.line.insert(text)
	case m.isTyping:
		return m.keyInWords(key, text)
	default:
		return m.keyInList(key)
	}
	return false
}

func (m *menu) paste(text string) {
	switch {
	case m.hasLine:
		m.line.insert(text)
	case strings.HasPrefix(text, "#") && m.words.String() == "":
		m.hasLine = true
		m.line.insert(text)
	case m.q.HasFreeText:
		m.isTyping, m.at = true, len(m.q.Options)
		m.words.insert(strings.ReplaceAll(text, "\n", " "))
	}
}

func (m *menu) keyInLine(key, text string) bool {
	if key != "enter" {
		if !m.line.edit(key) {
			m.line.insert(text)
		}
		m.hasLine = m.line.String() != ""
		return false
	}
	code, a, ok := state.ParseAnswer(m.line.String())
	m.line.clear()
	m.hasLine = false
	if !ok || code != m.code {
		m.problem = "That answer was for another question."
		return false
	}
	return m.answer(a)
}

func (m *menu) keyInWords(key, text string) bool {
	switch key {
	case "enter":
		if len(m.q.Options) > 0 && m.q.IsMultiSelect {
			m.isTyping = false
			return false
		}
		return m.answer(m.chosen())
	case "up", "shift+tab":
		if len(m.q.Options) > 0 {
			m.isTyping, m.at = false, len(m.q.Options)-1
		}
	default:
		if !m.words.edit(key) {
			m.words.insert(text)
		}
	}
	return false
}

func (m *menu) keyInList(key string) bool {
	switch key {
	case "up", "k":
		m.at = (m.at + m.rowCount() - 1) % m.rowCount()
	case "down", "j", "tab":
		m.at = (m.at + 1) % m.rowCount()
	case "space":
		if m.q.IsMultiSelect && m.at < len(m.ticked) {
			m.ticked[m.at] = !m.ticked[m.at]
		}
	case "enter":
		if m.at == len(m.q.Options) && m.words.String() == "" {
			m.isTyping = true
			return false
		}
		return m.answer(m.chosen())
	default:
		if n, err := strconv.Atoi(key); err == nil && n >= 1 && n <= m.rowCount() {
			m.at = n - 1
		}
	}
	return false
}

// chosen is the answer as the menu stands.
func (m *menu) chosen() state.Answer {
	a := state.Answer{Text: strings.TrimSpace(m.words.String())}
	if !m.q.IsMultiSelect {
		if m.at < len(m.q.Options) {
			return state.Answer{Options: []int{m.at}}
		}
		return a
	}
	for i, isTicked := range m.ticked {
		if isTicked {
			a.Options = append(a.Options, i)
		}
	}
	return a
}

func (m *menu) answer(a state.Answer) bool {
	if err := m.q.Check(a); err != nil {
		m.problem = err.Error()
		return false
	}
	m.reply <- a
	return true
}

// view draws the menu in at most height rows. The code comes first on the last
// row, where the plugin looks for it, so a narrow pane never cuts it off.
func (m *menu) view(width, height int) []string {
	var rows []string
	if len(m.q.Tabs) > 1 {
		rows = append(rows, dim.Render(fmt.Sprintf(" Question %d of %d", m.q.Active+1, len(m.q.Tabs))))
	}
	if m.q.Title != "" {
		rows = append(rows, bold.Render(ansi.Truncate(" "+m.q.Title, width, "…")))
	}
	text := wrap(markdownLink.ReplaceAllString(m.q.Text, "$1"), width-2)
	if most := max(1, height/3); len(text) > most {
		text = append(text[:most-1], "…")
	}
	for _, line := range text {
		rows = append(rows, " "+line)
	}
	for _, link := range markdownLink.FindAllStringSubmatch(m.q.Text, -1) {
		rows = append(rows, linkRows(link[2], width)...)
	}
	rows = append(rows, "")

	var foot []string
	if m.problem != "" {
		foot = append(foot, warn.Render(ansi.Truncate(" "+m.problem, width, "…")))
	}
	if m.hasLine {
		foot = append(foot, " "+ansi.Truncate(m.line.String(), width-2, "…"))
	}
	foot = append(foot, dim.Render(ansi.Truncate(" #"+m.code+" · "+m.help(), width, "…")))

	rows = append(rows, m.list(width, max(1, height-len(rows)-len(foot)))...)
	return append(rows, foot...)
}

var markdownLink = regexp.MustCompile(`\[([^\]]+)\]\((https?://[^)\s]+)\)`)

// linkRows shows a whole address with nothing added, so it can be copied, and
// each of its rows opens it.
func linkRows(address string, width int) []string {
	rows := strings.Split(ansi.Hardwrap(address, width, false), "\n")
	for i := range rows {
		rows[i] = ansi.SetHyperlink(address) + rows[i] + ansi.ResetHyperlink()
	}
	return rows
}

func (m *menu) help() string {
	switch {
	case m.isTyping:
		return "enter to answer · esc to stop"
	case m.q.IsMultiSelect:
		return "space to tick · enter to answer · esc to stop"
	}
	return "↑↓ to choose · enter to answer · esc to stop"
}

// list draws the rows around the chosen one that fit.
func (m *menu) list(width, height int) []string {
	rows := make([]string, 0, m.rowCount())
	first, last := 0, 0
	for i := range m.rowCount() {
		start := len(rows)
		rows = append(rows, m.row(i, width)...)
		if i == m.at {
			first, last = start, len(rows)
		}
	}
	if len(rows) <= height {
		return rows
	}
	from := min(max(0, last-height), first)
	return rows[from:min(len(rows), from+height)]
}

func (m *menu) row(i, width int) []string {
	pointer := "  "
	if i == m.at {
		pointer = "▸ "
	}
	label := ownAnswer
	switch {
	case i < len(m.q.Options) && m.q.IsMultiSelect:
		label = map[bool]string{true: "[x] ", false: "[ ] "}[m.ticked[i]] + m.q.Options[i]
	case i < len(m.q.Options):
		label = m.q.Options[i]
	case m.isTyping:
		label = "Your answer: " + m.words.String() + "▏"
	case m.words.String() != "":
		label = "Your answer: " + m.words.String()
	}
	lead := fmt.Sprintf(" %s%d. ", pointer, i+1)
	if len(m.q.Options) == 0 {
		lead = " " + pointer
	}
	lines := wrap(label, max(8, width-len([]rune(lead))-1))
	for n := range lines {
		if n == 0 {
			lines[n] = lead + lines[n]
		} else {
			lines[n] = strings.Repeat(" ", len([]rune(lead))) + lines[n]
		}
		if i == m.at {
			lines[n] = accent.Render(lines[n])
		}
	}
	return lines
}

func wrap(s string, width int) []string {
	return slices.Clone(strings.Split(ansi.Wrap(s, max(1, width), ""), "\n"))
}
