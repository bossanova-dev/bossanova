package plugins

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
)

// The other plugin commands' stub adds nothing.
func (s *agentsListStub) ListAddableAgents(context.Context) ([]*pb.AddableAgent, error) {
	return nil, s.err
}

func (s *agentsListStub) SaveAgent(context.Context, *pb.SaveAgentRequest) (*pb.SaveAgentResponse, error) {
	return nil, s.err
}
func (s *agentsListStub) RemoveAgent(context.Context, string) error { return s.err }

// acpDaemon installs an agent in the states given, one for each look at it.
type acpDaemon struct {
	agentsListStub
	states  []*pb.AddableAgent
	saved   []*pb.SaveAgentRequest
	removed string
}

func (d *acpDaemon) ListAddableAgents(context.Context) ([]*pb.AddableAgent, error) {
	next := d.states[0]
	if len(d.states) > 1 {
		d.states = d.states[1:]
	}
	return []*pb.AddableAgent{next}, nil
}

func (d *acpDaemon) SaveAgent(_ context.Context, req *pb.SaveAgentRequest) (*pb.SaveAgentResponse, error) {
	d.saved = append(d.saved, req)
	state := pb.AgentInstallState_AGENT_INSTALL_STATE_ADDED
	if req.GetIsFromRegistry() {
		state = pb.AgentInstallState_AGENT_INSTALL_STATE_INSTALLING
	}
	return &pb.SaveAgentResponse{Name: req.GetName(), State: state}, nil
}

func (d *acpDaemon) RemoveAgent(_ context.Context, name string) error {
	d.removed = name
	return nil
}

func runACP(t *testing.T, daemon *acpDaemon, args ...string) (string, error) {
	t.Helper()
	poll := acpPoll
	acpPoll = time.Millisecond
	t.Cleanup(func() { acpPoll = poll })
	cmd := New(func(*cobra.Command) (Client, error) { return daemon, nil }).ACPCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(t.Context())
	return out.String(), err
}

func goose(state pb.AgentInstallState, failure string) *pb.AddableAgent {
	return &pb.AddableAgent{Name: "goose", DisplayName: "Goose", State: state, Failure: failure}
}

func TestAnAgentFromTheRegistryIsAwaitedThenGivenItsKeys(t *testing.T) {
	t.Setenv("GOOSE_KEY", "private")
	t.Setenv("GOOSE_MODE", "auto")
	daemon := &acpDaemon{states: []*pb.AddableAgent{
		goose(pb.AgentInstallState_AGENT_INSTALL_STATE_INSTALLING, ""), goose(pb.AgentInstallState_AGENT_INSTALL_STATE_ADDED, ""),
	}}
	out, err := runACP(t, daemon, "add", "--env", "GOOSE_KEY", "--env", "GOOSE_MODE", "goose")
	if err != nil || out != "Added goose.\n" {
		t.Fatalf("%q, %v", out, err)
	}
	if len(daemon.saved) != 3 || !daemon.saved[0].GetIsFromRegistry() || daemon.saved[1].GetVariableValue() != "private" || daemon.saved[2].GetVariableName() != "GOOSE_MODE" {
		t.Fatalf("saved %v", daemon.saved)
	}

	daemon.states = []*pb.AddableAgent{goose(pb.AgentInstallState_AGENT_INSTALL_STATE_FAILED, "Install uv there.")}
	if _, err := runACP(t, daemon, "add", "goose"); err == nil || err.Error() != "Install uv there." {
		t.Fatalf("a failed install gave %v", err)
	}
	daemon.states = []*pb.AddableAgent{goose(pb.AgentInstallState_AGENT_INSTALL_STATE_AVAILABLE, "")}
	if out, err := runACP(t, daemon, "add", "goose"); err == nil {
		t.Fatalf("an install that vanished gave %q", out)
	}
	if _, err := runACP(t, daemon, "remove", "goose"); err != nil || daemon.removed != "goose" {
		t.Fatalf("removed %q, %v", daemon.removed, err)
	}
}

func TestAnAgentsCommandKeepsItsWords(t *testing.T) {
	daemon := &acpDaemon{}
	if out, err := runACP(t, daemon, "add", "--name", "my-agent", "--", "sh", "-c", "it's here"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := daemon.saved[0].GetCommand(); got != `'sh' '-c' 'it'\''s here'` {
		t.Fatalf("command = %s", got)
	}
}

func TestTheAddedAgentsAreListedWithTheirCommands(t *testing.T) {
	t.Setenv("BOSS_SETTINGS_PATH", filepath.Join(t.TempDir(), "settings.json"))
	if err := config.Save(config.Settings{Plugins: []config.PluginConfig{{
		Name: "my-agent", Path: "/plugins/bossd-plugin-acp",
		Config: map[string]string{config.ACPAgentKey: `{"command":"sh","args":["-c","agent"]}`},
	}}}); err != nil {
		t.Fatal(err)
	}
	if out, err := runACP(t, &acpDaemon{}, "list"); err != nil || !strings.Contains(out, "sh -c agent") {
		t.Fatalf("list = %q, %v", out, err)
	}
}
