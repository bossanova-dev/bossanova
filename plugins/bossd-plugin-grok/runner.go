package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/contract/plugin/agentruntime"
	"github.com/recurser/bossalib/contract/plugin/agentsession"
	"github.com/recurser/bossalib/contract/plugin/loginshell"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// Runner wraps agentruntime.Runner with grok argv building. agentruntime keeps
// one process per key for its lifetime, and a session can be resumed many
// times, so each run gets its own key and runs maps the session to its latest.
type Runner struct {
	*agentruntime.Runner
	launchConfig
	cmdFactory agentruntime.CommandFactory
	logger     zerolog.Logger

	mu   sync.Mutex
	runs map[string]string
}

// Option configures a Runner.
type Option func(*Runner)

// WithModel sets the fallback --model for launches without their own.
func WithModel(model string) Option { return func(r *Runner) { r.model = model } }

// WithEffort sets the fallback --effort for launches without their own.
func WithEffort(effort string) Option { return func(r *Runner) { r.effort = effort } }

// WithPermissionMode sets --permission-mode for every launch.
func WithPermissionMode(mode string) Option { return func(r *Runner) { r.permissionMode = mode } }

// WithDangerouslySkipPermissions adds --always-approve.
func WithDangerouslySkipPermissions(v bool) Option {
	return func(r *Runner) { r.dangerouslySkipPermissions = v }
}

// WithLoginShell runs grok through the operator's login shell so PATH shims
// resolve it.
func WithLoginShell(shell string) Option { return func(r *Runner) { r.loginShell = shell } }

// WithCommandFactory overrides process creation (tests).
func WithCommandFactory(f agentruntime.CommandFactory) Option {
	return func(r *Runner) { r.cmdFactory = f }
}

// NewRunner creates the grok process runner.
func NewRunner(logger zerolog.Logger, opts ...Option) *Runner {
	r := &Runner{logger: logger, runs: make(map[string]string)}
	for _, opt := range opts {
		opt(r)
	}
	var extra []agentruntime.Option
	if r.cmdFactory != nil {
		extra = append(extra, agentruntime.WithCommandFactory(r.cmdFactory))
	}
	r.Runner = agentruntime.NewRunner(logger, agentruntime.Options{
		BinaryName: pluginName,
		BuildArgv:  r.buildArgv,
		PostExit: func(orig error, tail []byte) error {
			return classifyExit(logger, orig, tail, time.Now())
		},
	}, extra...)
	return r
}

// optArgs carries a run's rendered grok arguments, as a JSON list, through the
// shared runtime to buildArgv. The runtime's options are strings, and an
// unattended run has any number of --allow rules.
const optArgs = "args"

func (r *Runner) buildArgv(in agentruntime.BuildArgvInput) []string {
	var args []string
	if json.Unmarshal([]byte(in.Options[optArgs]), &args) != nil {
		return nil
	}
	return loginshell.Wrap(r.loginShell, loginshell.Flags(r.loginShell), append([]string{"grok"}, args...))
}

// startRun launches a headless run and returns its Grok session id: the resumed
// one, the caller's when it is a UUID, or a new one. The plan arrives on stdin,
// never on argv.
func (r *Runner) startRun(ctx context.Context, store grokStore, req *bossanovav1.StartAgentRunRequest) (string, error) {
	id, isResume := req.GetSessionId(), false
	if req.GetResumeId() != "" {
		id, isResume = req.GetResumeId(), true
	}
	if !agentsession.IsCanonicalUUID(id) {
		if isResume {
			return "", fmt.Errorf("resume id %q is not a Grok session id", id)
		}
		id = uuid.NewString()
	}
	args := append(headlessArgs(), sessionArgs(store, id, isResume)...)
	args = append(args, r.sessionFlags(req.GetModel(), req.GetEffort(), req.GetWorkDir(), req.GetUnattendedPermissionPolicy())...)
	encoded, err := json.Marshal(args)
	if err != nil {
		return "", fmt.Errorf("encode grok arguments: %w", err)
	}
	env := maps.Clone(launchEnv)
	maps.Copy(env, headlessEnv)
	maps.Copy(env, req.GetExtraEnv())
	key, err := r.StartWithOptions(ctx, req.GetWorkDir(), req.GetPlan(), nil, uuid.NewString(), req.GetLogPath(), env, map[string]string{optArgs: string(encoded)})
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	r.runs[id] = key
	r.mu.Unlock()
	return id, nil
}

// headlessArgs are the flags of every run that reads its prompt from stdin.
func headlessArgs() []string {
	return []string{"--prompt-file", "/dev/stdin", "--output-format", "streaming-json", "--trust"}
}

// runKey maps the session id bossd holds to its latest run's process key.
func (r *Runner) runKey(id string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if key, ok := r.runs[id]; ok {
		return key
	}
	return id
}

func (r *Runner) stop(id string) error     { return r.Stop(r.runKey(id)) }
func (r *Runner) isRunning(id string) bool { return r.IsRunning(r.runKey(id)) }

// ErrRunStoppedEarly reports a run that exited 0 without finishing its turn.
var ErrRunStoppedEarly = errors.New("grok stopped before finishing")

// exitError is why a finished run failed, or nil. Grok exits 0 when a tool call
// needed an approval nobody could give, or when a turn hit its limit, and says
// so only in the stream's closing event.
func (r *Runner) exitError(id string) error {
	key := r.runKey(id)
	if err := r.ExitError(key); err != nil {
		return err
	}
	lines := r.History(key)
	for i := len(lines) - 1; i >= 0; i-- {
		if ev, ok := parseStreamEvent(lines[i].Text); ok && ev.Type == streamEnd {
			return stopReasonError(ev.StopReason)
		}
	}
	return nil
}

func stopReasonError(reason string) error {
	switch reason {
	case "", "end_turn":
		return nil
	case "cancelled":
		return fmt.Errorf("%w: a tool call needed an approval, which a headless run cannot give", ErrRunStoppedEarly)
	default:
		return fmt.Errorf("%w: %s", ErrRunStoppedEarly, reason)
	}
}
