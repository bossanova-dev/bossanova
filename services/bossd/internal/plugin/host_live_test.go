package plugin_test

import (
	"path/filepath"
	"testing"

	"github.com/recurser/bossalib/kit/config"
	pluginpkg "github.com/recurser/bossd/internal/plugin"
	"github.com/recurser/bossd/internal/plugin/pluginharness"
)

// An agent added while the daemon runs is served by a real plugin process at
// once, by the new process after it is replaced, and by none once unloaded.
func TestE2E_AgentLoadsReplacesAndUnloadsLive_Settings_AC541904(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a plugin")
	}
	dir := t.TempDir()
	host := newDiscoveryHost(t).host
	settings := config.Settings{AppDataDir: dir}
	if err := host.Start(t.Context(), nil, settings); err != nil {
		t.Fatal(err)
	}
	cfg := config.PluginConfig{
		Name: "goose", Path: pluginharness.PluginBinary(t, "bossd-plugin-acp"), Enabled: true,
		Config: map[string]string{config.ACPAgentKey: `{"name":"goose","command":"goose"}`},
	}
	serves := func(runner pluginpkg.AgentRunner) {
		t.Helper()
		if info, err := runner.GetInfo(t.Context()); err != nil || info.GetName() != "goose" {
			t.Fatalf("GetInfo() = %v, %v", info, err)
		}
		if n := len(host.Plugins()); n != 1 {
			t.Fatalf("%d plugins run, want 1", n)
		}
	}
	first, err := host.LoadAgent(t.Context(), cfg, settings)
	if err != nil {
		t.Fatal(err)
	}
	serves(first)
	if _, err := host.LoadAgent(t.Context(), cfg, settings); err != nil {
		t.Fatal(err)
	}
	serves(first)

	broken := cfg
	broken.Path = filepath.Join(dir, "missing")
	if _, err := host.LoadAgent(t.Context(), broken, settings); err == nil {
		t.Fatal("a plugin that does not exist loaded")
	}
	serves(first)

	host.Unload("goose")
	if _, err := first.GetInfo(t.Context()); err == nil || len(host.Plugins()) != 0 {
		t.Fatalf("after Unload, GetInfo() = %v and %d plugins run", err, len(host.Plugins()))
	}
	if err := host.Stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := host.LoadAgent(t.Context(), cfg, settings); err == nil {
		t.Fatal("a stopped host loaded an agent")
	}
}
