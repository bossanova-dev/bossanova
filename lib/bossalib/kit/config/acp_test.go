package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/recurser/bossalib/kit/config"
)

func TestAnAddedAgentFollowsTheACPPluginWhenItMoves(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"bossd-plugin-claude", "bossd-plugin-acp"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	configured := []config.PluginConfig{{Name: "goose", Path: "/no-such-prefix/bossd-plugin-acp", Enabled: true}}
	discovered := []config.PluginConfig{{Name: "claude", Path: filepath.Join(dir, "bossd-plugin-claude")}}
	healed, names := config.HealPluginPaths(configured, discovered)
	if len(names) != 1 || healed[0].Path != filepath.Join(dir, "bossd-plugin-acp") {
		t.Fatalf("healed %v to %q", names, healed[0].Path)
	}
	if !config.IsACPAgent(healed[0]) || config.IsACPAgent(discovered[0]) {
		t.Fatal("only the added agent is an ACP agent")
	}
}
