package agent

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sync"

	"github.com/rs/zerolog"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

var (
	_ Runner                                       = (*Dispatcher)(nil)
	_ RoutingRunner                                = (*Dispatcher)(nil)
	_ HeadlessCapabilityProfilePreflightDispatcher = (*Dispatcher)(nil)
	_ HeadlessLaunchOptionsDispatcher              = (*Dispatcher)(nil)
	_ NameResolver                                 = (*Dispatcher)(nil)
)

// ErrAgentNotLoaded is returned by Dispatcher methods when the resolved
// agent name has no entry in the runner registry.
var (
	ErrAgentNotLoaded                       = errors.New("agent not loaded")
	ErrHeadlessCapabilityProfileUnsupported = errors.New("headless capability profile unsupported")
)

// Dispatcher is a per-call agent router that implements AgentRunner by
// resolving the session's configured agent name to a concrete AgentRunner
// from a name-keyed registry. Sessions that don't specify an agent (or whose
// lookup errors) fall back to defaultAgent. Pure routing — no caching, no
// metrics.
type Dispatcher struct {
	mu           sync.RWMutex
	runners      map[string]Runner // guarded by mu
	lookup       func(sessionID string) (string, error)
	defaultAgent string
	logger       zerolog.Logger
}

// NewDispatcher builds a Dispatcher.
//
//   - runners is the registry of loaded agent runners keyed by plugin name
//     (typically derived from plugin.Host.AgentRunners()). A nil map is
//     accepted (lookups simply return the zero value), but lookup must not
//     be nil.
//   - lookup resolves a session ID to its configured agent name. The
//     dispatcher does not own any session store; the lifecycle wires this
//     closure with the actual DB lookup. Must not be nil — NewDispatcher
//     panics if it is, since a nil lookup is a programmer error that would
//     nil-deref on the first method call.
//   - defaultAgent is used when the session has no configured agent or when
//     lookup returns an empty string / error. Typically Settings.DefaultAgent
//     ("claude" by default).
//   - logger is used for diagnostics on lookup failures and unknown agents.
func NewDispatcher(runners map[string]Runner, lookup func(sessionID string) (string, error), defaultAgent string, logger zerolog.Logger) *Dispatcher {
	if lookup == nil {
		panic("agent.NewDispatcher: lookup must not be nil")
	}
	warnUnboundedStoppers(runners, logger)
	own := maps.Clone(runners)
	if own == nil {
		own = map[string]Runner{}
	}
	return &Dispatcher{
		runners:      own,
		lookup:       lookup,
		defaultAgent: defaultAgent,
		logger:       logger,
	}
}

// warnUnboundedStoppers turns StopByAgent's prose rule — "a future runner that
// talks to something remote must implement ContextualStopper rather than rely on
// this fallback" — into an observable fact, at the one place runners are
// registered.
//
// A warning, never a panic: a daemon must still come up, and a local synchronous
// runner that returns immediately is a legitimate non-implementer. The message
// is therefore worded as an observation about that runner's stop, not as a
// fault, and its value is that a reviewer or operator reading bossd.stderr.log
// after adding a remote runner sees the demotion instead of discovering it as a
// wedged create months later.
//
// It fires zero times in production today, which is the intended state rather
// than dead code: every entry of the map cmd/main.go builds is a *PluginRunner,
// and plugin_runner.go asserts that type against ContextualStopper at compile
// time. So the only things this can warn about are test fakes and the next
// runner someone adds.
func warnUnboundedStoppers(runners map[string]Runner, logger zerolog.Logger) {
	for name, runner := range runners {
		if runner == nil {
			continue
		}
		if _, ok := runner.(ContextualStopper); ok {
			continue
		}
		logger.Warn().
			Str("agent", name).
			Msg("agent runner does not implement ContextualStopper; its stop is unbounded and ignores the caller's deadline (harmless for a local runner that returns immediately, a defect for any runner that talks to something remote)")
	}
}

// resolve picks the agent name for sessionID, falling back to defaultAgent
// when lookup errors or returns empty. As an ergonomic exception: when the
// session has no configured agent AND only one runner is registered, that
// single runner wins regardless of defaultAgent. This lets the codex plugin
// (or any future single-plugin install) work out of the box without forcing
// operators to override Settings.DefaultAgent away from "claude".
//
// Returns the AgentRunner and the resolved name. A nil runner means no
// plugin is loaded under that name — callers must surface this as an
// error (or false, for IsRunning).
func (d *Dispatcher) resolve(sessionID string) (Runner, string) {
	name, err := d.lookup(sessionID)
	if err != nil {
		d.logger.Warn().
			Err(err).
			Str("session_id", sessionID).
			Str("default_agent", d.defaultAgent).
			Msg("agent lookup failed; falling back to default agent")
		name = ""
	}
	return d.resolveByName(name)
}

// SetRunner adds the named agent's runner, or replaces it, while the daemon runs.
func (d *Dispatcher) SetRunner(name string, runner Runner) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.runners[name] = runner
}

// DeleteRunner takes the named agent's runner away.
func (d *Dispatcher) DeleteRunner(name string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.runners, name)
}

// Start routes to the resolved agent's Start.
func (d *Dispatcher) Start(ctx context.Context, workDir, plan string, resume *string, sessionID, model, effort string, extraEnv map[string]string) (string, error) {
	runner, name := d.resolve(sessionID)
	if runner == nil {
		return "", fmt.Errorf("agent %q not loaded: %w", name, ErrAgentNotLoaded)
	}
	return runner.Start(ctx, workDir, plan, resume, sessionID, model, effort, extraEnv)
}

// Stop routes to the resolved agent's Stop.
func (d *Dispatcher) Stop(sessionID string) error {
	runner, name := d.resolve(sessionID)
	if runner == nil {
		return fmt.Errorf("agent %q not loaded: %w", name, ErrAgentNotLoaded)
	}
	return runner.Stop(sessionID)
}

// IsRunning routes to the resolved agent's IsRunning. If the resolved agent
// is not loaded, returns false and logs — IsRunning has no error channel
// and a true positive would be misleading.
func (d *Dispatcher) IsRunning(sessionID string) bool {
	runner, name := d.resolve(sessionID)
	if runner == nil {
		d.logger.Warn().
			Str("session_id", sessionID).
			Str("agent", name).
			Msg("IsRunning: agent not loaded")
		return false
	}
	return runner.IsRunning(sessionID)
}

// ExitError routes to the resolved agent's ExitError.
func (d *Dispatcher) ExitError(sessionID string) error {
	runner, name := d.resolve(sessionID)
	if runner == nil {
		return fmt.Errorf("agent %q not loaded: %w", name, ErrAgentNotLoaded)
	}
	return runner.ExitError(sessionID)
}

// Subscribe routes to the resolved agent's Subscribe.
func (d *Dispatcher) Subscribe(ctx context.Context, sessionID string) (<-chan OutputLine, error) {
	runner, name := d.resolve(sessionID)
	if runner == nil {
		return nil, fmt.Errorf("agent %q not loaded: %w", name, ErrAgentNotLoaded)
	}
	return runner.Subscribe(ctx, sessionID)
}

// History routes to the resolved agent's History. If the resolved agent is
// not loaded, returns nil — History has no error channel and an empty
// history is a safe default.
func (d *Dispatcher) History(sessionID string) []OutputLine {
	runner, name := d.resolve(sessionID)
	if runner == nil {
		d.logger.Warn().
			Str("session_id", sessionID).
			Str("agent", name).
			Msg("History: agent not loaded")
		return nil
	}
	return runner.History(sessionID)
}

// resolveByName picks the runner for agentName. Mirrors resolve() but skips
// the SQLite lookup: callers using StartByAgent already know the agent.
// Empty agentName + single loaded runner → that runner; otherwise empty →
// defaultAgent. Returns a nil runner when the resolved name is unknown.
func (d *Dispatcher) resolveByName(agentName string) (Runner, string) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if agentName == "" {
		if len(d.runners) == 1 {
			for k := range d.runners {
				return d.runners[k], k
			}
		}
		agentName = d.defaultAgent
	}
	return d.runners[agentName], agentName
}

// ResolveAgentName reports the agent name a by-agent launch would route to,
// without touching the registry entry or starting anything. It exists so
// callers that hold the dispatcher behind an interface (e.g. the session
// lifecycle deciding agent-keyed launch policy) resolve the name exactly the
// way routing will, including the empty-name fallbacks. The returned name may
// be unknown to the registry — the launch call itself surfaces "not loaded".
func (d *Dispatcher) ResolveAgentName(agentName string) string {
	_, name := d.resolveByName(agentName)
	return name
}

// StartByAgent routes Start to the named agent runner, decoupling routing
// from the agent-side tracking key. agentSessionID is forwarded as the
// runner.Start sessionID parameter (empty = plugin generates a fresh ID).
func (d *Dispatcher) StartByAgent(ctx context.Context, agentName, workDir, plan string, resume *string, agentSessionID, model, effort string, extraEnv map[string]string) (string, error) {
	runner, name := d.resolveByName(agentName)
	if runner == nil {
		return "", fmt.Errorf("agent %q not loaded: %w", name, ErrAgentNotLoaded)
	}
	return runner.Start(ctx, workDir, plan, resume, agentSessionID, model, effort, extraEnv)
}

// StartByAgentWithHeadlessCapabilityProfile routes an explicit required
// operation surface only to a runner that supports it. A required profile must
// never disappear on a provider that cannot enforce it.
func (d *Dispatcher) StartByAgentWithHeadlessCapabilityProfile(ctx context.Context, agentName, workDir, plan string, resume *string, agentSessionID, model, effort string, extraEnv map[string]string, profile bossanovav1.HeadlessCapabilityProfile) (string, error) {
	runner, name := d.resolveByName(agentName)
	if runner == nil {
		return "", fmt.Errorf("agent %q not loaded: %w", name, ErrAgentNotLoaded)
	}
	profiled, ok := runner.(HeadlessCapabilityProfileRunner)
	if !ok {
		return "", fmt.Errorf("agent %q: %w", name, ErrHeadlessCapabilityProfileUnsupported)
	}
	return profiled.StartWithHeadlessCapabilityProfile(ctx, workDir, plan, resume, agentSessionID, model, effort, extraEnv, profile)
}

// StartByAgentWithHeadlessLaunchOptions forwards the complete panel-less
// launch contract to a runner that supports it.
func (d *Dispatcher) StartByAgentWithHeadlessLaunchOptions(ctx context.Context, agentName, workDir, plan string, resume *string, agentSessionID, model, effort string, extraEnv map[string]string, options HeadlessLaunchOptions) (string, error) {
	runner, name := d.resolveByName(agentName)
	if runner == nil {
		return "", fmt.Errorf("agent %q not loaded: %w", name, ErrAgentNotLoaded)
	}
	launchRunner, ok := runner.(HeadlessLaunchOptionsRunner)
	if !ok {
		return "", fmt.Errorf("agent %q: headless launch options unsupported", name)
	}
	return launchRunner.StartWithHeadlessLaunchOptions(ctx, workDir, plan, resume, agentSessionID, model, effort, extraEnv, options)
}

// PreflightByAgentWithHeadlessCapabilityProfile routes a required capability
// check to the named runner without starting it. Required profiles fail closed
// when the selected runner does not implement the narrower preflight seam.
func (d *Dispatcher) PreflightByAgentWithHeadlessCapabilityProfile(ctx context.Context, agentName, workDir, model, effort string, extraEnv map[string]string, profile bossanovav1.HeadlessCapabilityProfile, projectTrust bossanovav1.ProjectTrustDecision) error {
	runner, name := d.resolveByName(agentName)
	if runner == nil {
		return fmt.Errorf("agent %q not loaded: %w", name, ErrAgentNotLoaded)
	}
	preflight, ok := runner.(HeadlessCapabilityProfilePreflightRunner)
	if !ok {
		return fmt.Errorf("agent %q: %w", name, ErrHeadlessCapabilityProfileUnsupported)
	}
	return preflight.PreflightHeadlessCapabilityProfile(ctx, workDir, model, effort, extraEnv, profile, projectTrust)
}

// StopByAgent routes Stop to the named agent runner, bounded by ctx.
//
// A runner that can honor the deadline (ContextualStopper — PluginRunner, i.e.
// every production agent) gets it. Anything else falls back to the unbounded
// Stop, which is sound only because the remaining implementations are local and
// synchronous: NoopRunner and the test fakes return immediately. A future runner that talks to something remote must
// implement ContextualStopper rather than rely on this fallback.
func (d *Dispatcher) StopByAgent(ctx context.Context, agentName, agentSessionID string) error {
	runner, name := d.resolveByName(agentName)
	if runner == nil {
		return fmt.Errorf("agent %q not loaded: %w", name, ErrAgentNotLoaded)
	}
	if stopper, ok := runner.(ContextualStopper); ok {
		return stopper.StopWithContext(ctx, agentSessionID)
	}
	return runner.Stop(agentSessionID)
}

// IsRunningByAgent routes IsRunning to the named agent runner. Returns false
// when the agent is unknown (mirrors Dispatcher.IsRunning's behavior).
func (d *Dispatcher) IsRunningByAgent(agentName, agentSessionID string) bool {
	runner, name := d.resolveByName(agentName)
	if runner == nil {
		d.logger.Warn().
			Str("agent", name).
			Str("agent_session_id", agentSessionID).
			Msg("IsRunningByAgent: agent not loaded")
		return false
	}
	return runner.IsRunning(agentSessionID)
}
