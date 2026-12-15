// Package recoveryprompt implements the TUI pop-up that asks a person to set
// up a recovery phrase while their verified device roster has none. It shows
// the phrase once, asks for its last group and installs only the public key.
package recoveryprompt

import (
	"context"
	"crypto/rand"
	"io"
	"sync/atomic"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/recoveryflow"
)

// Client is the daemon access the pop-up needs.
type Client = recoveryflow.Client

type phase int

const (
	phaseOffer phase = iota
	phaseShow
	phaseSaving
	phaseDone
	phaseFailed
)

type action int

const (
	actionSetUp action = iota
	actionLater
	actionCount
)

const installTimeout = 30 * time.Second

type installMsg struct {
	owner uint64
	err   error
}

// IsAsyncMsg reports whether msg is a background result owned by this pop-up.
func IsAsyncMsg(msg tea.Msg) bool {
	_, ok := msg.(installMsg)
	return ok
}

var modelIDs atomic.Uint64

// Model is the recovery-phrase pop-up.
type Model struct {
	client       Client
	ctx          context.Context
	random       io.Reader
	id           uint64
	previousView ui.View

	phase   phase
	cursor  int
	phrase  *recoveryflow.Phrase
	input   textinput.Model
	errText string
	done    bool
	width   int
}

// NewModel builds the pop-up, returning to previousView when it closes. Focus
// starts on Set up now: the prompt exists to get the phrase made.
func NewModel(c Client, ctx context.Context, previousView ui.View) Model {
	if ctx == nil {
		ctx = context.Background()
	}
	return Model{client: c, ctx: ctx, random: rand.Reader, id: modelIDs.Add(1), previousView: previousView}
}

func (m Model) Init() tea.Cmd { return nil }

func (m *Model) SetWidth(w int)       { m.width = w }
func (m Model) Width() int            { return m.width }
func (m Model) PreviousView() ui.View { return m.previousView }
func (m Model) Done() bool            { return m.done }

// Busy reports whether the public key is being installed.
func (m Model) Busy() bool { return m.phase == phaseSaving }

// TextEntryActive reports whether the confirmation field has focus.
func (m Model) TextEntryActive() bool { return m.phase == phaseShow }

func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		return m, nil
	case installMsg:
		return m.handleInstall(msg), nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	case tea.PasteMsg:
		if m.phase == phaseShow {
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(msg)
			return m, cmd
		}
	}
	return m, nil
}

func (m Model) handleKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	if m.done {
		return m, nil
	}
	key := msg.String()
	switch m.phase {
	case phaseOffer:
		switch key {
		case "esc":
			return m.close()
		case "left", "h", "shift+tab", "up", "k":
			m.cursor = max(0, m.cursor-1)
		case "right", "l", "tab", "down", "j":
			m.cursor = min(int(actionCount)-1, m.cursor+1)
		case "enter":
			if action(m.cursor) == actionLater {
				return m.close()
			}
			return m.start()
		}
		return m, nil
	case phaseShow:
		switch key {
		case "esc":
			return m.close()
		case "enter":
			return m.confirm()
		}
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(ui.NormalizePrintableKey(msg))
		m.errText = ""
		return m, cmd
	case phaseSaving:
		return m, nil
	case phaseDone, phaseFailed:
		if key == "enter" || key == "esc" {
			return m.close()
		}
	}
	return m, nil
}

func (m Model) start() (Model, tea.Cmd) {
	if m.client == nil {
		m.phase = phaseFailed
		m.errText = "Local daemon is unavailable."
		return m, nil
	}
	phrase, err := recoveryflow.NewPhrase(m.random)
	if err != nil {
		m.phase = phaseFailed
		m.errText = "Could not create a recovery phrase."
		return m, nil
	}
	m.phrase = phrase
	m.phase = phaseShow
	m.input = textinput.New()
	m.input.Prompt = "Last group: "
	m.input.Placeholder = "XXXX"
	m.input.CharLimit = 16
	m.input.SetWidth(16)
	cmd := m.input.Focus()
	return m, cmd
}

func (m Model) confirm() (Model, tea.Cmd) {
	if !m.phrase.Confirms(m.input.Value()) {
		m.errText = "That is not the last group. Check what you wrote down and try again."
		return m, nil
	}
	m.phase = phaseSaving
	m.errText = ""
	client, base, owner, phrase := m.client, m.ctx, m.id, m.phrase
	return m, func() tea.Msg {
		ctx, cancel := context.WithTimeout(base, installTimeout)
		defer cancel()
		return installMsg{owner: owner, err: phrase.Install(ctx, client)}
	}
}

func (m Model) handleInstall(msg installMsg) Model {
	if msg.owner != m.id || m.phase != phaseSaving {
		return m
	}
	m.forgetPhrase()
	if msg.err != nil {
		m.phase = phaseFailed
		m.errText = ui.RPCErrorMessage(msg.err)
		return m
	}
	m.phase = phaseDone
	return m
}

func (m *Model) forgetPhrase() {
	if m.phrase != nil {
		m.phrase.Clear()
		m.phrase = nil
	}
	m.input.SetValue("")
}

func (m Model) close() (Model, tea.Cmd) {
	m.forgetPhrase()
	m.done = true
	returnView := m.previousView
	return m, func() tea.Msg { return ui.RecoveryPromptClosedMsg{ReturnView: returnView} }
}
