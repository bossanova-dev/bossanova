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

	"github.com/recurser/bossalib/contract/plugin/acpagent"
	"github.com/recurser/bossalib/kit/config"
)

// A name is stored with every chat the agent has and names its folder.
var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// List returns the agents added to s, in their order there.
func List(s config.Settings) []acpagent.Agent {
	var agents []acpagent.Agent
	for _, p := range s.Plugins {
		if !config.IsACPAgent(p) {
			continue
		}
		var a acpagent.Agent
		if err := json.Unmarshal([]byte(p.Config[config.ACPAgentKey]), &a); err != nil {
			a = acpagent.Agent{}
		}
		a.Name = p.Name
		agents = append(agents, a)
	}
	return agents
}

// CheckName reports why name cannot be a new agent's, or nil.
func CheckName(s config.Settings, name string) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("agent name %q must be lower-case letters, digits and dashes", name)
	}
	i := slices.IndexFunc(s.Plugins, func(p config.PluginConfig) bool { return p.Name == name })
	if name == "acp" || i >= 0 && !config.IsACPAgent(s.Plugins[i]) {
		return fmt.Errorf("agent name %q is taken by a plugin", name)
	}
	return nil
}

// Add puts a into s, or updates the agent of that name and keeps its other
// settings. pluginPath is the ACP plugin.
func Add(s *config.Settings, a acpagent.Agent, pluginPath string) error {
	if err := CheckName(*s, a.Name); err != nil {
		return err
	}
	if a.Command == "" {
		return errors.New("an agent needs a command")
	}
	encoded, err := json.Marshal(a)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(s.Plugins, func(p config.PluginConfig) bool { return p.Name == a.Name })
	if i < 0 {
		i = len(s.Plugins)
		s.Plugins = append(s.Plugins, config.PluginConfig{Name: a.Name})
	}
	p := &s.Plugins[i]
	p.Path, p.Enabled = pluginPath, true
	p.Config = maps.Clone(p.Config)
	if p.Config == nil {
		p.Config = map[string]string{}
	}
	p.Config[config.ACPAgentKey] = string(encoded)
	return nil
}

// Remove takes an agent out of s. Its chats stay on disk, as they do for any
// agent that is no longer installed.
func Remove(s *config.Settings, name string) error {
	if !config.IsACPAgentName(*s, name) {
		return fmt.Errorf("no agent %q was added", name)
	}
	s.Plugins = slices.DeleteFunc(s.Plugins, func(p config.PluginConfig) bool { return p.Name == name })
	return nil
}

// SaveEnv keeps the variables a person gave for an agent where only they can
// read them. It adds to those saved before.
func SaveEnv(stateDir string, env map[string]string) error {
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
	return os.WriteFile(path, data, 0o600)
}
