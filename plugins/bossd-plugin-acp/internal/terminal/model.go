// Package terminal is the screen an ACP chat runs in: what the agent says goes
// to the scrollback, and below it are the status, the composer or the question
// the agent waits on.
package terminal

import (
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/recurser/bossd-plugin-acp/internal/state"
)

var (
	dim    = lipgloss.NewStyle().Faint(true)
	bold   = lipgloss.NewStyle().Bold(true)
	accent = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	warn   = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
)

const (
	// marker opens the composer, as bossd expects of an agent with no marker
	// of its own.
	marker = "❯ "
	// WorkingHint ends the status row while a turn runs.
	WorkingHint = "· esc to stop"
	// LimitHint opens the row that says the agent's plan has run out.
	LimitHint = "Usage limit reached"

	quitWindow = 2 * time.Second
	fallback   = 80
)

// The messages the chat sends its screen.
type (
	partialMsg string
	stateMsg   struct {
		busy  string
		since time.Time
		limit *state.TurnEnd
	}
	askMsg struct {
		code  string
		q     state.Question
		reply chan<- state.Answer
	}
	withdrawMsg struct{ code string }
	runMsg      struct {
		cmd  *exec.Cmd
		done chan<- error
	}
	tickMsg struct{}
)

// actions are what the screen asks of the chat.
type actions struct {
	send   func(text string)
	cancel func()
	resize func(width int)
	notice func(text string)
}

type model struct {
	agent   string
	do      actions
	width   int
	height  int
	input   composer
	partial string
	// busy says what is going on, and is empty while the agent waits.
	busy      string
	since     time.Time
	limit     *state.TurnEnd
	menu      *menu
	quitAt    time.Time
	isTicking bool
}

func newModel(agent string, do actions) model {
	return model{agent: agent, do: do, width: fallback, height: 24, busy: "Starting " + agent, since: time.Now()}
}

func (m model) Init() tea.Cmd { return tick() }

func tick() tea.Cmd { return tea.Tick(time.Second, func(time.Time) tea.Msg { return tickMsg{} }) }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = max(20, msg.Width), max(6, msg.Height)
		m.do.resize(m.width)
	case tea.PasteMsg:
		if m.menu != nil {
			m.menu.paste(msg.Content)
		} else {
			m.input.insert(msg.Content)
		}
	case tea.KeyPressMsg:
		return m.key(msg)
	case partialMsg:
		m.partial = string(msg)
	case stateMsg:
		m.busy, m.since, m.limit = msg.busy, msg.since, msg.limit
		if m.busy != "" && !m.isTicking {
			m.isTicking = true
			return m, tick()
		}
	case tickMsg:
		m.isTicking = m.busy != ""
		if m.isTicking {
			return m, tick()
		}
	case askMsg:
		m.menu = newMenu(msg.code, msg.q, msg.reply)
	case withdrawMsg:
		if m.menu != nil && m.menu.code == msg.code {
			m.menu = nil
		}
	case runMsg:
		return m, tea.ExecProcess(msg.cmd, func(err error) tea.Msg {
			msg.done <- err
			return nil
		})
	}
	return m, nil
}

func (m model) key(msg tea.KeyPressMsg) (model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "ctrl+c":
		return m.interrupt()
	case "esc":
		m.do.cancel()
		return m, nil
	}
	if m.menu != nil {
		if m.menu.key(key, msg.Text) {
			m.menu = nil
		}
		return m, nil
	}
	switch key {
	case "enter":
		m.submit()
	case "shift+enter", "alt+enter", "ctrl+j":
		m.input.insert("\n")
	case "ctrl+d":
		if m.input.String() == "" {
			return m, tea.Quit
		}
	default:
		if !m.input.edit(key) {
			m.input.insert(msg.Text)
		}
	}
	return m, nil
}

// interrupt stops the turn, then clears the composer, then on a second press
// leaves the chat.
func (m model) interrupt() (model, tea.Cmd) {
	switch {
	case m.busy != "" || m.menu != nil:
		m.do.cancel()
	case m.input.String() != "":
		m.input.clear()
	case time.Since(m.quitAt) < quitWindow:
		return m, tea.Quit
	default:
		m.quitAt = time.Now()
	}
	return m, nil
}

func (m *model) submit() {
	text := strings.TrimSpace(m.input.String())
	m.input.clear()
	if text == "" {
		return
	}
	// An answer that arrives after its question has gone is not a message.
	if _, _, ok := state.ParseAnswer(text); ok {
		m.do.notice("That question was already answered.")
		return
	}
	m.do.send(text)
}

func (m model) View() tea.View {
	var rows []string
	if m.partial != "" {
		partial := wrap(m.partial, m.width)
		rows = append(rows, partial[max(0, len(partial)-m.height/2):]...)
	}
	if m.menu != nil {
		return tea.NewView(strings.Join(append(rows, m.menu.view(m.width, max(6, m.height-len(rows)-1))...), "\n"))
	}
	if m.limit != nil {
		rows = append(rows, warn.Render(ansi.Truncate(" "+limitText(*m.limit), m.width, "…")))
	}
	if m.busy != "" {
		rows = append(rows, m.status())
	}
	rule := dim.Render(strings.Repeat("─", m.width))
	rows = append(rows, rule)
	typed, x, y := m.input.rows(m.width - len([]rune(marker)) - 1)
	from := max(0, y-max(1, m.height/2)+1)
	to := min(len(typed), from+max(1, m.height/2))
	top := len(rows)
	for i, row := range typed[from:to] {
		lead := strings.Repeat(" ", len([]rune(marker)))
		if i == 0 {
			lead = marker
		}
		rows = append(rows, lead+row)
	}
	rows = append(rows, rule, dim.Render(ansi.Truncate(" "+m.footer(), m.width, "…")))
	v := tea.NewView(strings.Join(rows, "\n"))
	v.Cursor = tea.NewCursor(len([]rune(marker))+x, top+y-from)
	return v
}

func (m model) status() string {
	elapsed := time.Since(m.since).Round(time.Second)
	return ansi.Truncate(fmt.Sprintf(" %s %s… %s %s", accent.Render("●"), m.busy, elapsed, WorkingHint), m.width, "…")
}

func (m model) footer() string {
	if time.Since(m.quitAt) < quitWindow {
		return "Press ctrl+c again to leave"
	}
	return m.agent
}

// limitText says a plan ran out, with the time it comes back written so the
// plugin can read it.
func limitText(end state.TurnEnd) string {
	if end.ResetsAt == nil {
		return LimitHint
	}
	return LimitHint + " · resets " + end.ResetsAt.Local().Format(time.RFC3339)
}

// printed is a record as it goes to the scrollback. Replies are not here: they
// are printed line by line as they arrive.
func printed(r state.Record, width int) []string {
	switch {
	case r.Kind == state.RecordUser:
		lines := wrap(r.Text, width-3)
		for i := range lines {
			lines[i] = accent.Render("▌") + " " + bold.Render(lines[i])
		}
		return append(slices.Insert(lines, 0, ""), "")
	case r.Kind == state.RecordStep && !r.Step.IsRunning:
		text := r.Step.String()
		if r.Step.Result != "" {
			text += " · " + r.Step.Result
		}
		if r.Step.IsError {
			return []string{warn.Render(ansi.Truncate("  ✗ "+text, width, "…"))}
		}
		return []string{dim.Render(ansi.Truncate("  ✓ "+text, width, "…"))}
	case r.Kind == state.RecordQuestion:
		return []string{dim.Render(ansi.Truncate("  ? "+strings.ReplaceAll(r.Question.Text, "\n", " ")+" → "+r.Answer, width, "…"))}
	case r.Kind == state.RecordNotice:
		return dimLines("  "+r.Text, width)
	case r.Kind == state.RecordTurnEnd && r.End.Error != "":
		lines := wrap(r.End.Error, width-3)
		for i := range lines {
			lines[i] = warn.Render("  " + lines[i])
		}
		return lines
	case r.Kind == state.RecordTurnEnd && r.End.StopReason == "cancelled":
		return []string{dim.Render("  Stopped.")}
	}
	return nil
}

func dimLines(s string, width int) []string {
	lines := wrap(s, width)
	for i := range lines {
		lines[i] = dim.Render(lines[i])
	}
	return lines
}
