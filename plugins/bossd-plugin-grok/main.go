// Package main is the entry point for the Grok agent plugin. It serves
// AgentRunnerService over go-plugin gRPC so bossd can drive xAI's `grok` CLI.
package main

import (
	"os"

	"github.com/rs/zerolog"

	sharedplugin "github.com/recurser/bossalib/contract/plugin/plugin"
)

func main() {
	logger := zerolog.New(os.Stderr).With().
		Timestamp().
		Str("plugin", pluginName).
		Logger()
	defer sharedplugin.InitErrorTracking(logger, "grok")()

	logger.Info().Msg("starting Grok agent plugin")

	sharedplugin.ServePlugin(logger, sharedplugin.PluginTypeAgentRunner, newAgentRunnerPlugin(logger, runnerOptsFromEnv(logger)...))
}

// runnerOptsFromEnv reads the per-plugin settings bossd's plugin host exports
// as BOSS_PLUGIN_<key>.
func runnerOptsFromEnv(logger zerolog.Logger) []Option {
	var opts []Option
	if os.Getenv("BOSS_PLUGIN_dangerously_skip_permissions") == "true" {
		opts = append(opts, WithDangerouslySkipPermissions(true))
	}
	if mode := os.Getenv("BOSS_PLUGIN_permission_mode"); mode != "" {
		if validPermissionMode(mode) {
			opts = append(opts, WithPermissionMode(mode))
		} else {
			logger.Warn().Str("permission_mode", mode).Msg("ignoring unknown grok permission mode setting")
		}
	}
	if model := os.Getenv("BOSS_PLUGIN_model"); model != "" {
		opts = append(opts, WithModel(model))
	}
	if effort := os.Getenv("BOSS_PLUGIN_effort"); effort != "" {
		opts = append(opts, WithEffort(effort))
	}
	if shell := os.Getenv("BOSS_PLUGIN_login_shell"); shell != "" {
		opts = append(opts, WithLoginShell(shell))
	}
	return opts
}
