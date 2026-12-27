package acpagents

import (
	"archive/tar"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/contract/plugin/acpagent"
	"github.com/recurser/bossalib/kit/config"
)

type fakeLoader struct {
	loaded map[string]config.PluginConfig
	err    error
}

func (l *fakeLoader) LoadAgent(_ context.Context, cfg config.PluginConfig, _ config.Settings) error {
	if l.err != nil {
		return l.err
	}
	l.loaded[cfg.Name] = cfg
	return nil
}

func (l *fakeLoader) UnloadAgent(_ context.Context, name string) { delete(l.loaded, name) }

// newMachine is a machine with Claude's plugin, whose registry offers Goose.
func newMachine(t *testing.T, body []byte, checksum string) (*Manager, *fakeLoader) {
	t.Helper()
	dir := t.TempDir()
	// #nosec G302 -- the test's own plugin
	if err := os.WriteFile(filepath.Join(dir, "bossd-plugin-acp"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BOSS_SETTINGS_PATH", filepath.Join(dir, "settings.json"))
	if err := config.Save(config.Settings{
		AppDataDir: dir, DefaultAgent: "claude",
		Plugins: []config.PluginConfig{{Name: "claude", Path: filepath.Join(dir, "bossd-plugin-claude"), Enabled: true}},
	}); err != nil {
		t.Fatal(err)
	}
	registry, installer := serveAgent(t, body, checksum)
	loader := &fakeLoader{loaded: map[string]config.PluginConfig{}}
	lookPath := func(name string) (string, error) {
		if name == "my-agent" {
			return "/usr/bin/my-agent", nil
		}
		return "", errors.New("not found")
	}
	m := NewManager(registry.URL, lookPath, loader, zerolog.Nop())
	m.registry.Client, m.installer.Client = registry.Client, installer.Client
	t.Cleanup(m.Close)
	return m, loader
}

func settle(t *testing.T, m *Manager) Item {
	t.Helper()
	m.running.Wait()
	items, err := m.Items(t.Context())
	if err != nil || len(items) != 1 || items[0].State == Installing {
		t.Fatalf("Items() = %+v, %v", items, err)
	}
	return items[0]
}

func TestAnAgentFromTheRegistryIsInstalledLoadedAndRemoved_Settings_AC541901(t *testing.T) {
	body := tarball(t, tar.Header{Name: "bin/goose", Typeflag: tar.TypeReg, Mode: 0o755})
	m, loader := newMachine(t, body, sum(body))
	if got := settle(t, m); got.State != Available {
		t.Fatalf("before adding, %+v", got)
	}
	name, state, err := m.Save(t.Context(), Request{Name: "goose", FromRegistry: true})
	if err != nil || name != "goose" || state != Installing {
		t.Fatalf("Save() = %q, %v, %v", name, state, err)
	}
	if got := settle(t, m); got.State != Added {
		t.Fatalf("after adding, %+v", got)
	}
	settings, err := config.Load()
	if err != nil || !config.IsACPAgentName(settings, "goose") || loader.loaded["goose"].Path == "" {
		t.Fatalf("settings = %+v, loaded = %+v, %v", settings.Plugins, loader.loaded, err)
	}

	settings.DefaultAgent = "goose"
	if err := config.Save(settings); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Save(t.Context(), Request{Name: "goose", VariableName: "KEY", VariableValue: "private"}); err != nil {
		t.Fatal(err)
	}
	dir, err := config.ACPStateDir(settings, "goose")
	if err != nil {
		t.Fatal(err)
	}
	keys := filepath.Join(dir, acpagent.EnvFile)
	if _, err := os.Stat(keys); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(t.Context(), "goose", func(string) string { return "claude" }); err != nil {
		t.Fatal(err)
	}
	settings, err = config.Load()
	if err != nil || config.IsACPAgentName(settings, "goose") || settings.DefaultAgent != "claude" || len(loader.loaded) != 0 {
		t.Fatalf("after removing: settings = %+v, loaded = %+v, %v", settings, loader.loaded, err)
	}
	for _, path := range []string{keys, filepath.Join(dir, versionsDir)} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s is still there: %v", path, err)
		}
	}
}

func TestAFailedInstallSaysWhyAndAddsNothing_Settings_AC541902(t *testing.T) {
	body := tarball(t, tar.Header{Name: "bin/goose", Typeflag: tar.TypeReg, Mode: 0o755})
	for name, tc := range map[string]struct {
		checksum string
		loadErr  error
		want     error
	}{
		"another checksum":    {sum([]byte("other")), nil, errChecksumMismatch},
		"a plugin that fails": {sum(body), errors.New("secret detail"), errors.New("secret detail")},
	} {
		t.Run(name, func(t *testing.T) {
			m, loader := newMachine(t, body, tc.checksum)
			loader.err = tc.loadErr
			if _, _, err := m.Save(t.Context(), Request{Name: "goose", FromRegistry: true}); err != nil {
				t.Fatal(err)
			}
			if got := settle(t, m); got.State != Failed || got.Failure != failureWords(tc.want) {
				t.Fatalf("after a failure, %+v", got)
			}
			if settings, err := config.Load(); err != nil || len(settings.Plugins) != 1 {
				t.Fatalf("plugins = %+v, %v", settings.Plugins, err)
			}
		})
	}
}

func TestAReplacementThatFailsLeavesTheAgentAsItWas(t *testing.T) {
	m, loader := newMachine(t, nil, "")
	if _, _, err := m.Save(t.Context(), Request{Name: "mine", Command: "my-agent acp"}); err != nil {
		t.Fatal(err)
	}
	loader.err = errors.New("no")
	if _, _, err := m.Save(t.Context(), Request{Name: "mine", Command: "my-agent other", VariableName: "KEY", VariableValue: "private"}); err == nil {
		t.Fatal("a plugin that fails was saved")
	}
	settings, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if agents := config.ACPAgents(settings); len(agents) != 1 || agents[0].Args[0] != "acp" {
		t.Fatalf("agents = %+v", agents)
	}
	dir, err := config.ACPStateDir(settings, "mine")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, acpagent.EnvFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the key was kept: %v", err)
	}
}

// A download that is still running when its agent is removed must not add it again.
func TestARemovedAgentStaysRemovedWhenItsDownloadEnds(t *testing.T) {
	body := tarball(t, tar.Header{Name: "bin/goose", Typeflag: tar.TypeReg, Mode: 0o755})
	m, loader := newMachine(t, body, sum(body))
	save := func() {
		t.Helper()
		if _, _, err := m.Save(t.Context(), Request{Name: "goose", FromRegistry: true}); err != nil {
			t.Fatal(err)
		}
	}
	save()
	settle(t, m)
	started, release := make(chan struct{}), make(chan struct{})
	inner := m.installer.Client.Transport
	m.installer.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		close(started)
		<-release
		return inner.RoundTrip(r.WithContext(context.Background()))
	})}
	save()
	<-started
	if err := m.Remove(t.Context(), "goose", func(string) string { return "claude" }); err != nil {
		t.Fatal(err)
	}
	close(release)
	if got := settle(t, m); got.State != Available || len(loader.loaded) != 0 {
		t.Fatalf("after removing, %+v and loaded %v", got, loader.loaded)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAnAgentIsAddedByItsCommandWithAKey_Settings_AC541903(t *testing.T) {
	m, loader := newMachine(t, nil, "")
	name, state, err := m.Save(t.Context(), Request{Name: "My Agent", Command: `my-agent acp --mode "very careful"`})
	if err != nil || name != "my-agent" || state != Added {
		t.Fatalf("Save() = %q, %v, %v", name, state, err)
	}
	settings, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	agents := config.ACPAgents(settings)
	if len(agents) != 1 || agents[0].Title() != "My Agent" || agents[0].Command != "my-agent" || len(agents[0].Args) != 3 || agents[0].Args[2] != "very careful" {
		t.Fatalf("agents = %+v", agents)
	}
	if loader.loaded["my-agent"].Name == "" {
		t.Fatal("the agent was not loaded")
	}
	if _, _, err := m.Save(t.Context(), Request{Name: "my-agent", VariableName: "OPENAI_API_KEY", VariableValue: "k"}); err != nil {
		t.Fatal(err)
	}
	dir, err := config.ACPStateDir(settings, "my-agent")
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, acpagent.EnvFile)); err != nil || string(data) != `{"OPENAI_API_KEY":"k"}` {
		t.Fatalf("saved %s, %v", data, err)
	}
}

func TestSaveRefusesWhatCannotBeAnAgent(t *testing.T) {
	m, _ := newMachine(t, nil, "")
	for name, r := range map[string]Request{
		"a built-in agent's name":     {Name: "Claude", Command: "my-agent"},
		"a command not here":          {Name: "x", Command: "nowhere acp"},
		"no command":                  {Name: "x", Command: "  "},
		"a key for no agent":          {Name: "x", VariableName: "KEY", VariableValue: "v"},
		"a key with a bad name":       {Name: "x", Command: "my-agent", VariableName: "A=B", VariableValue: "v"},
		"a built-in agent's entry":    {Name: "codex-acp", FromRegistry: true},
		"a registry's unchecked file": {Name: "goose", FromRegistry: true},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := m.Save(t.Context(), r)
			var refusal *Refusal
			if !errors.As(err, &refusal) {
				t.Fatalf("Save(%+v) = %v, want a refusal", r, err)
			}
		})
	}
}
