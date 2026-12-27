package config

import (
	"path/filepath"
	"slices"
)

// acpPluginBinary serves every agent that speaks the Agent Client Protocol.
// Each such agent is a plugins[] entry of its own that points at this binary,
// so an entry named after the binary itself is no agent (see
// nonDiscoverablePlugins).
const acpPluginBinary = pluginPrefix + "acp"

// The config keys an ACP agent's entry carries. ACPStateDirKey is set by the
// daemon as it starts the plugin.
const (
	ACPAgentKey    = "agent"
	ACPStateDirKey = "state_dir"
)

// IsACPAgent reports whether p is an agent the person added over ACP.
func IsACPAgent(p PluginConfig) bool {
	return filepath.Base(p.Path) == acpPluginBinary && pluginPrefix+p.Name != acpPluginBinary
}

// IsACPAgentName reports whether name is an ACP agent in s.
func IsACPAgentName(s Settings, name string) bool {
	return slices.ContainsFunc(s.Plugins, func(p PluginConfig) bool { return p.Name == name && IsACPAgent(p) })
}

// ACPPluginPath is where the ACP plugin is: beside the discovered plugins.
func ACPPluginPath(discovered []PluginConfig) (string, bool) {
	for _, p := range discovered {
		if path := filepath.Join(filepath.Dir(p.Path), acpPluginBinary); isExecutableFile(path) {
			return path, true
		}
	}
	return "", false
}

// ACPStateDir is where one ACP agent keeps its chats, its key values and what
// was installed for it.
func ACPStateDir(s Settings, name string) (string, error) {
	dir, ok, err := ConfiguredAppDataDir(s)
	if err != nil {
		return "", err
	}
	if !ok {
		if dir, err = DefaultAppDataDir(); err != nil {
			return "", err
		}
	}
	return filepath.Join(dir, "acp", name), nil
}

// MoveACPAgents points every ACP agent at the plugin binary in pluginDir.
func MoveACPAgents(cfgs []PluginConfig, pluginDir string) {
	for i := range cfgs {
		if IsACPAgent(cfgs[i]) {
			cfgs[i].Path = filepath.Join(pluginDir, acpPluginBinary)
		}
	}
}
