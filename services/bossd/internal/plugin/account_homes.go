package plugin

import "github.com/recurser/bossalib/kit/config"

// injectAccountHomes tells the antigravity plugin which folder holds the
// per-account HOMEs agy runs with, where a chat's conversation may be kept.
func injectAccountHomes(pluginName string, cfg map[string]string, settings config.Settings) map[string]string {
	if pluginName != "antigravity" {
		return cfg
	}
	dir, err := config.AgentAccountHomesDir(settings, pluginName)
	if err != nil {
		return cfg
	}
	next := make(map[string]string, len(cfg)+1)
	for k, v := range cfg {
		next[k] = v
	}
	next["account_homes_dir"] = dir
	return next
}
