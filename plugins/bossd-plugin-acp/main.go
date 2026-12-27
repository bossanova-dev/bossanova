// Package main is the ACP agent plugin. It serves AgentRunnerService over
// go-plugin gRPC for any agent that speaks the Agent Client Protocol: bossd
// starts one copy per agent the person added, each with its own name and
// command. The same binary is the client those chats run in.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/rs/zerolog"

	sharedplugin "github.com/recurser/bossalib/contract/plugin/plugin"

	"github.com/recurser/bossd-plugin-acp/internal/state"
)

func main() {
	if len(os.Args) > 1 {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGHUP)
		err := runClient(ctx, os.Args[1], os.Args[2:])
		stop()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	logger := zerolog.New(os.Stderr).With().Timestamp().Str("plugin", "acp").Logger()
	defer sharedplugin.InitErrorTracking(logger, "acp")()

	cfg, err := configFromEnv()
	if err != nil {
		logger.Error().Err(err).Msg("ACP agent settings are incomplete")
	} else if err := cfg.dir.SaveAgent(cfg.agent); err != nil {
		logger.Error().Err(err).Msg("could not save ACP agent settings")
	}
	logger.Info().Str("agent", cfg.agent.Name).Msg("starting ACP agent plugin")
	sharedplugin.ServePlugin(logger, sharedplugin.PluginTypeAgentRunner, newAgentRunnerPlugin(logger, cfg))
}

// config is one agent's settings, which bossd's plugin host exports as
// BOSS_PLUGIN_<key>.
type config struct {
	agent                      state.Agent
	dir                        state.Dir
	model                      string
	effort                     string
	mode                       string
	loginShell                 string
	dangerouslySkipPermissions bool
}

func configFromEnv() (config, error) {
	get := func(key string) string { return os.Getenv("BOSS_PLUGIN_" + key) }
	cfg := config{
		dir:                        state.Dir(get("state_dir")),
		model:                      get("model"),
		effort:                     get("effort"),
		mode:                       get("mode"),
		loginShell:                 get("login_shell"),
		dangerouslySkipPermissions: get("dangerously_skip_permissions") == "true",
	}
	if err := json.Unmarshal([]byte(get("agent")), &cfg.agent); err != nil {
		return cfg, fmt.Errorf("read agent: %w", err)
	}
	if cfg.agent.Name == "" || cfg.agent.Command == "" || cfg.dir == "" {
		return cfg, fmt.Errorf("agent %q needs a name, a command and a state directory", cfg.agent.Name)
	}
	return cfg, nil
}
