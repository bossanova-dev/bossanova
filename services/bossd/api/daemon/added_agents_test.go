package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"
	"github.com/rs/zerolog"
	"google.golang.org/protobuf/proto"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossd/internal/acpagents"
	"github.com/recurser/bossd/internal/agent"
)

// agentLoader loads an agent the way the daemon does: into its clients.
type agentLoader struct{ clients *agent.Clients }

func (l agentLoader) LoadAgent(_ context.Context, cfg config.PluginConfig, _ config.Settings) error {
	l.clients.Set(cfg.Name, &listAgentsFakeClient{})
	return nil
}

func (l agentLoader) UnloadAgent(_ context.Context, name string) { l.clients.Delete(name) }

func TestAnAddedAgentIsConfiguredAndRemovedLikeAnyOther_Settings_AC541906(t *testing.T) {
	path := writeRawSettings(t, `{"cloud_control": "full"}`)
	dir := filepath.Dir(path)
	// #nosec G306 -- the test's own plugin
	if err := os.WriteFile(filepath.Join(dir, "bossd-plugin-acp"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(config.Settings{
		AppDataDir: dir, CloudControl: string(config.CloudControlFull),
		Plugins: []config.PluginConfig{{Name: "claude", Path: filepath.Join(dir, "bossd-plugin-claude"), Enabled: true}},
	}); err != nil {
		t.Fatal(err)
	}
	clients := agent.NewClients(map[string]agent.RunnerClient{"claude": &listAgentsFakeClient{}})
	manager := acpagents.NewManager("", func(name string) (string, error) {
		if name != "my-agent" {
			return "", errors.New("not found")
		}
		return name, nil
	}, agentLoader{clients}, zerolog.Nop())
	t.Cleanup(manager.Close)
	srv := New(Config{Logger: zerolog.Nop(), AgentClients: clients, AddedAgents: manager})

	_, err := srv.SaveAgent(t.Context(), connect.NewRequest(&pb.SaveAgentRequest{Name: "My Agent", Command: "elsewhere acp"}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("a command that is not there gave %v", err)
	}
	saved, err := srv.SaveAgent(t.Context(), connect.NewRequest(&pb.SaveAgentRequest{Name: "My Agent", Command: "my-agent acp"}))
	if err != nil || saved.Msg.GetName() != "my-agent" || saved.Msg.GetState() != pb.AgentInstallState_AGENT_INSTALL_STATE_ADDED {
		t.Fatalf("SaveAgent() = %v, %v", saved, err)
	}

	got, err := srv.UpdateDaemonSettings(t.Context(), &pb.DaemonSettingsUpdate{
		DefaultAgent: proto.String("my-agent"),
		Agents:       []*pb.DaemonAgentSettingsUpdate{{Name: "my-agent", Model: proto.String("large"), IsPermissionBypassEnabled: proto.Bool(true)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := &pb.DaemonAgentSettings{Name: "my-agent", DisplayName: "My Agent", IsAdded: true, Model: "large", IsPermissionBypassEnabled: true}
	if agents := got.GetSettings().GetAgents(); len(agents) != 2 || !proto.Equal(agents[1], want) || agents[0].GetIsAdded() {
		t.Fatalf("agents = %v, want claude and %v", agents, want)
	}

	if _, err := srv.RemoveAgent(t.Context(), connect.NewRequest(&pb.RemoveAgentRequest{Name: "my-agent"})); err != nil {
		t.Fatal(err)
	}
	after, err := srv.GetDaemonSettings(t.Context())
	if err != nil || len(after.GetSettings().GetAgents()) != 1 || after.GetSettings().GetDefaultAgent() != "claude" {
		t.Fatalf("after removing, %v, %v", after, err)
	}
}
