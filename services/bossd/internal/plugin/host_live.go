package plugin

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/recurser/bossalib/kit/config"
)

var errHostNotRunning = errors.New("the plugin host is not running")

// launchPlugin launches a plugin under the settings the daemon started with.
func (h *Host) launchPlugin(ctx context.Context, cfg config.PluginConfig) (managedPlugin, error) {
	return h.launchPluginWith(ctx, cfg, h.settings)
}

// LoadAgent launches an agent plugin while the daemon runs, in place of a
// loaded one of that name, and returns a handle that follows its restarts.
// settings are the ones that name the plugin. The plugin it replaces keeps
// serving until the new one is up, and stays if the new one fails.
func (h *Host) LoadAgent(ctx context.Context, cfg config.PluginConfig, settings config.Settings) (AgentRunner, error) {
	h.mu.Lock()
	isRunning := h.cancel != nil
	h.mu.Unlock()
	if !isRunning {
		return nil, errHostNotRunning
	}
	defer h.launching.lock(cfg.Name)()
	mp, err := h.launchPluginWith(ctx, cfg, settings)
	if err != nil {
		return nil, err
	}
	if mp.agentRunner == nil {
		h.kill(mp)
		return nil, errors.New("the plugin runs no agent")
	}

	h.mu.Lock()
	if h.cancel == nil { // Stop won while the plugin launched
		h.mu.Unlock()
		h.kill(mp)
		return nil, errHostNotRunning
	}
	var replaced []managedPlugin
	h.plugins, replaced = takeNamed(h.plugins, cfg.Name)
	h.plugins = append(h.plugins, mp)
	h.misses = slices.DeleteFunc(h.misses, func(m missedPlugin) bool { return m.cfg.Name == cfg.Name })
	delete(h.restartState, cfg.Name)
	h.mu.Unlock()

	for _, old := range replaced {
		h.kill(old)
	}
	return &agentRunnerProxy{host: h, name: cfg.Name}, nil
}

// Unload stops the named plugin and forgets it, so that nothing relaunches it.
func (h *Host) Unload(name string) {
	defer h.launching.lock(name)()
	h.mu.Lock()
	var removed []managedPlugin
	h.plugins, removed = takeNamed(h.plugins, name)
	h.misses = slices.DeleteFunc(h.misses, func(m missedPlugin) bool { return m.cfg.Name == name })
	delete(h.restartState, name)
	h.mu.Unlock()
	for _, p := range removed {
		h.kill(p)
	}
}

// nameLocks keeps two launches of one plugin apart, because each writes the
// plugin's state directory as it starts.
type nameLocks struct{ byName sync.Map }

// lock locks name and returns the unlock.
func (l *nameLocks) lock(name string) func() {
	found, _ := l.byName.LoadOrStore(name, &sync.Mutex{})
	mu, _ := found.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// restartIfLive restarts dead unless LoadAgent or Unload has taken it away since
// the health check saw it. Starting it again would put its old settings back.
func (h *Host) restartIfLive(ctx context.Context, dead managedPlugin) {
	defer h.launching.lock(dead.cfg.Name)()
	h.mu.Lock()
	live := slices.ContainsFunc(h.plugins, func(p managedPlugin) bool {
		return p.cfg.Name == dead.cfg.Name && p.client == dead.client
	})
	h.mu.Unlock()
	if live {
		h.restartPlugin(ctx, dead)
	}
}

// takeNamed splits plugins into those kept and those called name. It returns
// new slices, because the health loop reads copies of the old one.
func takeNamed(plugins []managedPlugin, name string) (kept, taken []managedPlugin) {
	for _, p := range plugins {
		if p.cfg.Name == name {
			taken = append(taken, p)
		} else {
			kept = append(kept, p)
		}
	}
	return kept, taken
}

func (h *Host) kill(p managedPlugin) {
	if p.client == nil {
		return
	}
	killWithTimeout(h.logger, p.cfg.Name, p.client.Kill, pluginPID(p.client), killTimeout)
}
