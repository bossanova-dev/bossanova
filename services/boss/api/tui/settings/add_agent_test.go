package settings

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/recurser/boss/internal/domain/rpcerr"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
)

type fakeAddAgentClient struct {
	agents  []*pb.AddableAgent
	saved   []*pb.SaveAgentRequest
	removed string
	err     error
}

func (f *fakeAddAgentClient) ListAddableAgents(context.Context) ([]*pb.AddableAgent, error) {
	return slices.Clone(f.agents), nil
}

func (f *fakeAddAgentClient) SaveAgent(_ context.Context, req *pb.SaveAgentRequest) (*pb.SaveAgentResponse, error) {
	f.saved = append(f.saved, req)
	return &pb.SaveAgentResponse{Name: req.GetName()}, f.err
}

func (f *fakeAddAgentClient) RemoveAgent(_ context.Context, name string) error {
	f.removed = name
	return f.err
}

func addable(name, title string, state pb.AgentInstallState) *pb.AddableAgent {
	return &pb.AddableAgent{Name: name, DisplayName: title, Description: "An agent", State: state}
}

func newAddAgent(t *testing.T) (AddAgentModel, *fakeAddAgentClient) {
	t.Helper()
	t.Setenv("BOSS_SETTINGS_PATH", filepath.Join(t.TempDir(), "settings.json"))
	if err := config.Save(config.Settings{Plugins: []config.PluginConfig{{
		Name: "my-agent", Path: "/plugins/bossd-plugin-acp", Config: map[string]string{config.ACPAgentKey: `{"command":"my-agent","args":["acp"]}`},
	}}}); err != nil {
		t.Fatal(err)
	}
	client := &fakeAddAgentClient{agents: []*pb.AddableAgent{
		addable("gemini", "Gemini CLI", pb.AgentInstallState_AGENT_INSTALL_STATE_AVAILABLE),
		addable("goose", "Goose", pb.AgentInstallState_AGENT_INSTALL_STATE_AVAILABLE),
		addable("cursor", "Cursor", pb.AgentInstallState_AGENT_INSTALL_STATE_COMMAND_ONLY),
	}}
	m := NewAddAgentModel(client, t.Context())
	m.SetSize(80, 30)
	return deliverAgents(t, m, m.load()), client
}

// deliverAgents runs cmd and hands what it returns to the model, and so on.
func deliverAgents(t *testing.T, m AddAgentModel, cmd tea.Cmd) AddAgentModel {
	t.Helper()
	for range 10 {
		msg := runCmd(cmd)
		switch msg.(type) {
		case addableAgentsMsg, agentSavedMsg:
		default:
			return m
		}
		var next tea.Model
		next, cmd = m.Update(msg)
		m = next.(AddAgentModel)
		if _, isList := msg.(addableAgentsMsg); isList && len(m.awaited) > 0 {
			return m // the next message is a poll a second away
		}
	}
	return m
}

func typeKeys(t *testing.T, m AddAgentModel, keys ...tea.KeyPressMsg) AddAgentModel {
	t.Helper()
	for _, key := range keys {
		next, cmd := m.Update(key)
		m = next.(AddAgentModel)
		if m.isBusy {
			m = deliverAgents(t, m, cmd)
		}
	}
	return m
}

func text(s string) []tea.KeyPressMsg {
	var keys []tea.KeyPressMsg
	for _, r := range s {
		keys = append(keys, keyPress(r))
	}
	return keys
}

func TestAddAgentFiltersAsTypedAndFollowsTheDownload_Settings_AC541907(t *testing.T) {
	m, client := newAddAgent(t)
	if view := stripANSI(m.View().Content); !strings.Contains(view, "Gemini CLI") || !strings.Contains(view, "my-agent acp") {
		t.Fatalf("the list misses an agent:\n%s", view)
	}
	m = typeKeys(t, m, text("goo")...)
	if view := stripANSI(m.View().Content); strings.Contains(view, "Gemini") || !strings.Contains(view, "Goose") {
		t.Fatalf("typing did not filter:\n%s", view)
	}

	client.agents[1] = addable("goose", "Goose", pb.AgentInstallState_AGENT_INSTALL_STATE_INSTALLING)
	client.agents[1].DownloadPercent = 62
	m = typeKeys(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(client.saved) != 1 || !client.saved[0].GetIsFromRegistry() || client.saved[0].GetName() != "goose" {
		t.Fatalf("saved %v", client.saved)
	}
	if view := stripANSI(m.View().Content); !strings.Contains(view, "62%") {
		t.Fatalf("no progress:\n%s", view)
	}

	client.agents[1] = addable("goose", "Goose", pb.AgentInstallState_AGENT_INSTALL_STATE_ADDED)
	next, cmd := m.Update(addAgentTickMsg{id: m.id})
	m = deliverAgents(t, next.(AddAgentModel), cmd)
	if view := stripANSI(m.View().Content); !strings.Contains(view, "Goose is ready") {
		t.Fatalf("not ready:\n%s", view)
	}

	m = typeKeys(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m = typeKeys(t, m, text("KEY")...)
	m = typeKeys(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m = typeKeys(t, m, text("private")...)
	if view := stripANSI(m.View().Content); strings.Contains(view, "private") {
		t.Fatalf("the key shows:\n%s", view)
	}
	m = typeKeys(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := client.saved[1]; got.GetName() != "goose" || got.GetVariableName() != "KEY" || got.GetVariableValue() != "private" {
		t.Fatalf("saved %v", got)
	}

	m = typeKeys(t, m, tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	if view := stripANSI(m.View().Content); !strings.Contains(view, "Remove Goose?") || client.removed != "" {
		t.Fatalf("removing did not ask:\n%s", view)
	}
	typeKeys(t, m, keyPress('y'))
	if client.removed != "goose" {
		t.Fatalf("removed %q", client.removed)
	}
}

func TestAddAgentByItsCommandShowsTheDaemonsRefusal(t *testing.T) {
	m, client := newAddAgent(t)
	client.err = rpcerr.New(rpcerr.FailedPrecondition, errors.New("“nowhere” isn’t a command on this machine."))
	m = typeKeys(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
	m = typeKeys(t, m, text("mine")...)
	m = typeKeys(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m = typeKeys(t, m, text("nowhere acp")...)
	m = typeKeys(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := client.saved[0]; got.GetName() != "mine" || got.GetCommand() != "nowhere acp" {
		t.Fatalf("saved %v", got)
	}
	if view := stripANSI(m.View().Content); !strings.Contains(view, "isn’t a command on this machine.") || !strings.Contains(view, "nowhere acp") {
		t.Fatalf("the refusal or what was typed is missing:\n%s", view)
	}
}
