package settings

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/domain/rpcerr"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
)

// AddAgentClient adds agents to this computer's daemon.
type AddAgentClient interface {
	ListAddableAgents(context.Context) ([]*pb.AddableAgent, error)
	SaveAgent(context.Context, *pb.SaveAgentRequest) (*pb.SaveAgentResponse, error)
	RemoveAgent(context.Context, string) error
}

// addAgentPoll is how often the list is read while an agent downloads.
const addAgentPoll = time.Second

// addAgentForm is which form, if any, covers the list.
type addAgentForm int

const (
	addAgentNoForm addAgentForm = iota
	addAgentCommandForm
	addAgentKeyForm
)

// AddAgentModel is Settings › Add agent: the public registry's agents, filtered
// as the person types, and the ones already added here.
type AddAgentModel struct {
	client AddAgentClient
	ctx    context.Context
	id     uint64

	search   textinput.Model
	agents   []*pb.AddableAgent
	settings config.Settings
	loaded   bool
	cursor   int

	form   addAgentForm
	fields [2]textinput.Model
	field  int
	// subject is the agent a key form or a removal is about.
	subject    *pb.AddableAgent
	isRemoving bool // asks before it removes subject
	isBusy     bool
	// awaited are the agents added from here that are not ready yet.
	awaited []string

	err           error
	loadErr       error // of the last reading of the list
	notice        string
	cancel        bool
	width, height int
}

type addableAgentsMsg struct {
	id     uint64
	agents []*pb.AddableAgent
	err    error
}

type agentSavedMsg struct {
	id     uint64
	notice string
	// awaited is the agent that downloads now, if any.
	awaited string
	err     error
}

type addAgentTickMsg struct{ id uint64 }

var addAgentModelIDs atomic.Uint64

// NewAddAgentModel constructs the screen. Load the list with Init.
func NewAddAgentModel(client AddAgentClient, ctx context.Context) AddAgentModel {
	search := textinput.New()
	search.Prompt = "Search: "
	search.SetWidth(40)
	search.Focus()
	settings, _ := config.Load()
	return AddAgentModel{client: client, ctx: ctx, id: addAgentModelIDs.Add(1), search: search, settings: settings}
}

func (m AddAgentModel) Init() tea.Cmd {
	return tea.Batch(textinput.Blink, m.load())
}

func (m AddAgentModel) load() tea.Cmd {
	client, ctx, id := m.client, m.ctx, m.id
	if client == nil {
		return nil
	}
	return func() tea.Msg {
		agents, err := client.ListAddableAgents(ctx)
		return addableAgentsMsg{id: id, agents: agents, err: err}
	}
}

func (m AddAgentModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case addableAgentsMsg:
		if msg.id != m.id {
			return m, nil
		}
		return m.showAgents(msg)
	case addAgentTickMsg:
		if msg.id != m.id {
			return m, nil
		}
		return m, m.load()
	case agentSavedMsg:
		if msg.id != m.id {
			return m, nil
		}
		m.isBusy, m.err = false, msg.err
		if msg.err != nil {
			return m, nil
		}
		m.form, m.isRemoving, m.notice = addAgentNoForm, false, msg.notice
		if msg.awaited != "" {
			m.awaited = append(slices.Clone(m.awaited), msg.awaited)
		}
		return m, m.load()
	case tea.KeyMsg:
		if m.isBusy {
			return m, nil
		}
		switch {
		case m.isRemoving:
			return m.updateRemoving(msg)
		case m.form != addAgentNoForm:
			return m.updateForm(msg)
		}
		return m.updateList(msg)
	}
	return m.updateInputs(msg)
}

// updateInputs hands paste, blink and typing to the field being typed in.
func (m AddAgentModel) updateInputs(msg tea.Msg) (AddAgentModel, tea.Cmd) {
	var cmd tea.Cmd
	msg = ui.NormalizePrintableKey(msg)
	if m.form != addAgentNoForm {
		m.fields[m.field], cmd = m.fields[m.field].Update(msg)
		return m, cmd
	}
	before := m.search.Value()
	m.search, cmd = m.search.Update(msg)
	if m.search.Value() != before {
		m.cursor = 0
	}
	return m, cmd
}

func (m AddAgentModel) showAgents(msg addableAgentsMsg) (AddAgentModel, tea.Cmd) {
	m.loaded = true
	if settings, err := config.Load(); err == nil {
		m.settings = settings
	}
	m.loadErr = msg.err
	if msg.err == nil {
		m.agents = msg.agents
	}
	for _, a := range m.agents {
		i := slices.Index(m.awaited, a.GetName())
		if i < 0 || a.GetState() == pb.AgentInstallState_AGENT_INSTALL_STATE_INSTALLING {
			continue
		}
		m.awaited = slices.Delete(slices.Clone(m.awaited), i, i+1)
		if a.GetState() == pb.AgentInstallState_AGENT_INSTALL_STATE_ADDED {
			m.notice = a.GetDisplayName() + " is ready. Press enter on it if it needs an API key."
		}
	}
	m.cursor = max(0, min(m.cursor, len(m.shown())-1))
	if len(m.awaited) == 0 && !slices.ContainsFunc(m.agents, isInstalling) {
		return m, nil
	}
	id := m.id
	return m, tea.Tick(addAgentPoll, func(time.Time) tea.Msg { return addAgentTickMsg{id: id} })
}

func isInstalling(a *pb.AddableAgent) bool {
	return a.GetState() == pb.AgentInstallState_AGENT_INSTALL_STATE_INSTALLING
}

// shown are the agents that match the search: the registry's, then any added by
// its command.
func (m AddAgentModel) shown() []*pb.AddableAgent {
	if rpcerr.KindOf(m.loadErr) == rpcerr.Unimplemented {
		return nil // connected to the cloud: this computer's agents aren't the ones meant
	}
	all := slices.Clone(m.agents)
	for _, a := range config.ACPAgents(m.settings) {
		if !slices.ContainsFunc(m.agents, func(r *pb.AddableAgent) bool { return r.GetName() == a.Name }) {
			all = append(all, &pb.AddableAgent{
				Name: a.Name, DisplayName: a.Title(), Description: strings.Join(append([]string{a.Command}, a.Args...), " "),
				State: pb.AgentInstallState_AGENT_INSTALL_STATE_ADDED,
			})
		}
	}
	query := strings.ToLower(strings.TrimSpace(m.search.Value()))
	return slices.DeleteFunc(all, func(a *pb.AddableAgent) bool {
		return !strings.Contains(strings.ToLower(a.GetDisplayName()+" "+a.GetName()+" "+a.GetDescription()), query)
	})
}

func (m AddAgentModel) selected() *pb.AddableAgent {
	if shown := m.shown(); m.cursor < len(shown) {
		return shown[m.cursor]
	}
	return nil
}

func (m AddAgentModel) updateList(msg tea.KeyMsg) (AddAgentModel, tea.Cmd) {
	switch msg.String() {
	case "esc":
		if m.search.Value() != "" {
			m.search.SetValue("")
			m.cursor = 0
			return m, nil
		}
		m.cancel = true
		return m, nil
	case "up":
		m.cursor = max(0, m.cursor-1)
		return m, nil
	case "down":
		m.cursor = max(0, min(len(m.shown())-1, m.cursor+1))
		return m, nil
	case "tab":
		return m.openForm(addAgentCommandForm, nil)
	case "ctrl+d":
		if a := m.selected(); a.GetState() == pb.AgentInstallState_AGENT_INSTALL_STATE_ADDED {
			m.subject, m.isRemoving, m.err, m.notice = a, true, nil, ""
		}
		return m, nil
	case "enter":
		return m.choose(m.selected())
	}
	return m.updateInputs(msg)
}

// choose does what enter means for an agent, by where it stands.
func (m AddAgentModel) choose(a *pb.AddableAgent) (AddAgentModel, tea.Cmd) {
	m.err, m.notice = nil, ""
	if a == nil {
		return m, nil
	}
	switch a.GetState() {
	case pb.AgentInstallState_AGENT_INSTALL_STATE_AVAILABLE, pb.AgentInstallState_AGENT_INSTALL_STATE_FAILED:
		return m.save(&pb.SaveAgentRequest{Name: a.GetName(), IsFromRegistry: true}, agentSavedMsg{awaited: a.GetName()})
	case pb.AgentInstallState_AGENT_INSTALL_STATE_ADDED:
		return m.openForm(addAgentKeyForm, a)
	case pb.AgentInstallState_AGENT_INSTALL_STATE_COMMAND_ONLY:
		return m.openForm(addAgentCommandForm, a)
	case pb.AgentInstallState_AGENT_INSTALL_STATE_INSTALLING, pb.AgentInstallState_AGENT_INSTALL_STATE_UNSPECIFIED:
	}
	return m, nil
}

func (m AddAgentModel) save(req *pb.SaveAgentRequest, saved agentSavedMsg) (AddAgentModel, tea.Cmd) {
	return m.run(saved, func(ctx context.Context) error {
		_, err := m.client.SaveAgent(ctx, req)
		return err
	})
}

// run makes a change and then sends done, with the error if there was one.
func (m AddAgentModel) run(done agentSavedMsg, change func(context.Context) error) (AddAgentModel, tea.Cmd) {
	if m.client == nil {
		return m, nil
	}
	m.isBusy = true
	ctx := m.ctx
	done.id = m.id
	return m, func() tea.Msg {
		done.err = change(ctx)
		return done
	}
}

func (m AddAgentModel) openForm(form addAgentForm, a *pb.AddableAgent) (AddAgentModel, tea.Cmd) {
	m.form, m.subject, m.field, m.err, m.notice = form, a, 0, nil, ""
	for i := range m.fields {
		m.fields[i] = textinput.New()
		m.fields[i].Prompt = ""
		m.fields[i].SetWidth(50)
	}
	if form == addAgentKeyForm {
		m.fields[0].Placeholder = "OPENAI_API_KEY"
		m.fields[1].EchoMode = textinput.EchoPassword
	} else {
		m.fields[0].Placeholder = "my-agent"
		m.fields[0].SetValue(a.GetName())
		m.fields[1].Placeholder = "my-agent acp"
	}
	return m, m.fields[0].Focus()
}

func (m AddAgentModel) updateForm(msg tea.KeyMsg) (AddAgentModel, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.form, m.err = addAgentNoForm, nil
		return m, nil
	case "tab", "shift+tab", "up", "down":
		m.fields[m.field].Blur()
		m.field = 1 - m.field
		return m, m.fields[m.field].Focus()
	case "enter":
		if m.field == 0 {
			m.fields[0].Blur()
			m.field = 1
			return m, m.fields[1].Focus()
		}
		name := strings.TrimSpace(m.fields[0].Value())
		if m.form == addAgentKeyForm {
			return m.save(&pb.SaveAgentRequest{Name: m.subject.GetName(), VariableName: name, VariableValue: strings.TrimSpace(m.fields[1].Value())},
				agentSavedMsg{notice: "Saved. " + m.subject.GetDisplayName() + " uses it from its next chat."})
		}
		command := strings.TrimSpace(m.fields[1].Value())
		if name == "" || command == "" {
			m.err = fmt.Errorf("give the agent a name and a command")
			return m, nil
		}
		return m.save(&pb.SaveAgentRequest{Name: name, Command: command}, agentSavedMsg{notice: name + " is ready."})
	}
	return m.updateInputs(msg)
}

func (m AddAgentModel) updateRemoving(msg tea.KeyMsg) (AddAgentModel, tea.Cmd) {
	switch msg.String() {
	case "y", "Y", "enter":
		name := m.subject.GetName()
		return m.run(agentSavedMsg{notice: "Removed " + m.subject.GetDisplayName() + "."}, func(ctx context.Context) error {
			return m.client.RemoveAgent(ctx, name)
		})
	case "n", "N", "esc":
		m.isRemoving, m.err = false, nil
	}
	return m, nil
}

// errorWords is what went wrong, in the daemon's words when it gave some.
func errorWords(err error) string {
	if words := rpcerr.Message(err); words != "" && rpcerr.KindOf(err) == rpcerr.FailedPrecondition {
		return words
	}
	return ui.RPCErrorMessage(err)
}

// Cancelled reports whether the person left the screen.
func (m AddAgentModel) Cancelled() bool { return m.cancel }

// Err is the last failure, or nil.
func (m AddAgentModel) Err() error { return cmp.Or(m.err, m.loadErr) }

// Settings are the settings as last read, with the agents added since.
func (m AddAgentModel) Settings() config.Settings { return m.settings }

// SetSize sets the size to draw in.
func (m *AddAgentModel) SetSize(width, height int) { m.width, m.height = width, height }

// Height and SetHeight let the app keep a line for a toast.
func (m AddAgentModel) Height() int           { return m.height }
func (m *AddAgentModel) SetHeight(height int) { m.height = height }

// Width is the width drawn in.
func (m AddAgentModel) Width() int { return m.width }

// TextEntryActive is always true: the search takes every printable key.
func (m AddAgentModel) TextEntryActive() bool { return true }
