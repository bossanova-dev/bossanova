package plugins

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/recurser/boss/internal/domain/acpagents"
	"github.com/recurser/bossalib/kit/config"
)

func runACP(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := New(nil).ACPCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(t.Context())
	return out.String(), err
}

func TestAnAgentIsAddedByItsCommandAndRemoved(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"bossd-plugin-claude", "bossd-plugin-acp"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	settings, err := json.Marshal(map[string]any{
		"app_data_dir": dir,
		"plugins":      []config.PluginConfig{{Name: "claude", Path: filepath.Join(dir, "bossd-plugin-claude"), Enabled: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, settings, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BOSS_SETTINGS_PATH", path)
	t.Setenv("MY_AGENT_KEY", "private")

	if out, err := runACP(t, "add", "--name", "my-agent", "--env", "MY_AGENT_KEY", "--", "sh", "-c", "agent"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	saved, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if agents := acpagents.List(saved); len(agents) != 1 || agents[0].Name != "my-agent" || strings.Join(agents[0].Args, " ") != "-c agent" {
		t.Fatalf("agents = %+v", agents)
	}
	if data, err := os.ReadFile(path); err != nil || bytes.Contains(data, []byte("private")) {
		t.Fatalf("the settings hold the agent's key, or: %v", err)
	}
	if out, err := runACP(t, "remove", "my-agent"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err := runACP(t, "list"); err != nil || !strings.HasPrefix(out, "No agents added") {
		t.Fatalf("list = %q, %v", out, err)
	}
}
