package acpagents

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/recurser/bossalib/contract/plugin/acpagent"
	"github.com/recurser/bossalib/kit/config"
)

// A name is stored with every chat the agent has and names its folder.
var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// agentName turns the name a person typed into one an agent can have.
func agentName(typed string) string {
	name := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, strings.ToLower(strings.TrimSpace(typed)))
	return strings.Trim(name, "-")
}

// checkName reports why name cannot be an added agent's, or nil.
func checkName(s config.Settings, name string) error {
	if !validName.MatchString(name) {
		return refusef("An agent’s name needs a letter or a digit, and at most 64 characters.")
	}
	i := slices.IndexFunc(s.Plugins, func(p config.PluginConfig) bool { return p.Name == name })
	if name == "acp" || slices.Contains(slices.Collect(maps.Values(builtIn)), name) || i >= 0 && !config.IsACPAgent(s.Plugins[i]) {
		return refusef("“%s” is already the name of an agent or plugin. Choose another.", name)
	}
	return nil
}

// pluginEntry is the plugins[] entry that runs a. pluginPath is the ACP plugin.
func pluginEntry(a acpagent.Agent, pluginPath string) (config.PluginConfig, error) {
	encoded, err := json.Marshal(a)
	if err != nil {
		return config.PluginConfig{}, err
	}
	return config.PluginConfig{
		Name: a.Name, Path: pluginPath, Enabled: true,
		Config: map[string]string{config.ACPAgentKey: string(encoded)},
	}, nil
}

// saveEnv keeps the variables a person gave for an agent where only they can
// read them. It adds to those saved before.
func saveEnv(stateDir string, env map[string]string) error {
	if len(env) == 0 {
		return nil
	}
	path := filepath.Join(stateDir, acpagent.EnvFile)
	saved := map[string]string{}
	// #nosec G304 -- the agent's own state directory
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &saved); err != nil {
			return fmt.Errorf("read saved variables: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	maps.Copy(saved, env)
	data, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	// Moved into place, because an agent that is starting can read it now.
	f, err := os.CreateTemp(stateDir, ".env-")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}
