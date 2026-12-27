package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/recurser/bossalib/contract/plugin/loginshell"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossd/internal/acpagents"
	"github.com/recurser/bossd/internal/agent"
)

const lookPathTimeout = 10 * time.Second

// wireACPAgents lets a person add agents that speak the Agent Client Protocol
// while the daemon runs.
func (w *daemonWiring) wireACPAgents() {
	w.acpAgents = acpagents.NewManager(os.Getenv("BOSS_ACP_REGISTRY_URL"), w.lookAgentCommand, liveAgents{w: w}, log.Logger)
	w.deferCleanup(w.acpAgents.Close)
}

// lookAgentCommand finds a command on the daemon's PATH, or on the one the
// person's login shell sets, which is the one agents start with.
func (w *daemonWiring) lookAgentCommand(name string) (string, error) {
	path, err := exec.LookPath(name)
	shell := w.settings.LoginShell
	if err == nil || !loginshell.IsSupported(shell) {
		return path, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), lookPathTimeout)
	defer cancel()
	// sh inherits the login shell's PATH, and knows "command" everywhere; "which" isn't always there.
	argv := loginshell.Wrap(shell, loginshell.Flags(shell), []string{"sh", "-c", `command -v -- "$1"`, "sh", name})
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) // #nosec G204 -- the operator's own shell; Wrap quotes name
	cmd.WaitDelay = time.Second
	out, shellErr := cmd.Output()
	if shellErr != nil {
		return "", errors.Join(err, shellErr)
	}
	// A start-up file can print lines of its own first.
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	found := lines[len(lines)-1]
	if !filepath.IsAbs(found) { // a shell's own command, such as "cd"
		return "", err
	}
	return found, nil
}

// liveAgents puts an agent into, and takes it out of, everything the daemon
// starts agents through.
type liveAgents struct{ w *daemonWiring }

func (l liveAgents) LoadAgent(ctx context.Context, cfg config.PluginConfig, settings config.Settings) error {
	loaded, err := l.w.pluginHost.LoadAgent(ctx, cfg, settings)
	if err != nil {
		return err
	}
	client, ok := loaded.(agent.RunnerClient)
	if !ok {
		return fmt.Errorf("plugin %s does not satisfy the agent client", cfg.Name)
	}
	if _, known := l.w.agentClients.Lookup(cfg.Name); !known {
		// A replaced plugin keeps its runner, which remembers the runs it started.
		l.w.agentRunner.SetRunner(cfg.Name, l.w.pluginRunner(cfg.Name, client))
	}
	l.w.agentClients.Set(cfg.Name, client)
	return nil
}

func (l liveAgents) UnloadAgent(ctx context.Context, name string) {
	l.stopChats(ctx, name)
	l.w.agentClients.Delete(name)
	l.w.agentRunner.DeleteRunner(name)
	// One can have started while the others stopped.
	l.stopChats(ctx, name)
	l.w.pluginHost.Unload(name)
}

func (l liveAgents) stopChats(ctx context.Context, name string) {
	chats, err := l.w.agentChats.ListWithTmuxSession(ctx)
	if err != nil {
		log.Warn().Err(err).Str("agent", name).Msg("could not list the chats of a removed agent")
	}
	for _, chat := range chats {
		if chat.AgentName != name {
			continue
		}
		if err := l.w.lifecycle.StopChat(ctx, chat.SessionID, chat.AgentSessionID); err != nil {
			log.Warn().Err(err).Str("agent", name).Str("chat_id", chat.ID).Msg("could not stop a removed agent's chat")
		}
	}
}
