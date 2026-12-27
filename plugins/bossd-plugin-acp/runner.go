package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/recurser/bossalib/contract/plugin/agenterr"
	"github.com/recurser/bossalib/contract/plugin/agentruntime"
	"github.com/recurser/bossalib/contract/plugin/agentsession"
	"github.com/recurser/bossalib/contract/plugin/loginshell"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"

	"github.com/recurser/bossd-plugin-acp/internal/client"
	"github.com/recurser/bossd-plugin-acp/internal/state"
)

const readyMarker = "❯"

// runner starts the client. agentruntime keeps one process per key for its
// lifetime, and a chat can run many times, so each run gets its own key and
// runs maps the chat to its latest.
type runner struct {
	*agentruntime.Runner
	config
	// self is this binary.
	self string

	mu   sync.Mutex
	runs map[string]string
}

func newRunner(logger zerolog.Logger, cfg config, extra ...agentruntime.Option) *runner {
	self, err := os.Executable()
	if err != nil {
		logger.Error().Err(err).Msg("could not find the plugin's own path")
	}
	r := &runner{config: cfg, self: self, runs: map[string]string{}}
	r.Runner = agentruntime.NewRunner(logger, agentruntime.Options{BinaryName: cfg.agent.Name, BuildArgv: r.buildArgv}, extra...)
	return r
}

// policy says what the agent may do without asking. A chat can carry a list of
// allowed commands too, and whatever is not on it is still asked.
func (r *runner) policy(p *bossanovav1.UnattendedPermissionPolicy, isUnattended bool, workDir string) client.Policy {
	policy := client.Policy{AllowAll: r.dangerouslySkipPermissions, NobodyWatches: isUnattended}
	if p == nil {
		return policy
	}
	policy.Commands = p.GetAllowedCommandPrefixes()
	if root := firstNonEmpty(p.GetWorktreePath(), workDir); filepath.IsAbs(root) && filepath.Clean(root) != "/" {
		policy.Roots = []string{filepath.Clean(root)}
	}
	return policy
}

func (r *runner) launch(id, model, effort string) launch {
	return launch{
		StateDir: r.dir, ChatID: id, Mode: r.mode,
		Model: firstNonEmpty(model, r.model), Effort: firstNonEmpty(effort, r.effort),
	}
}

func (r *runner) buildInteractiveCommand(req *bossanovav1.BuildInteractiveCommandRequest) (*bossanovav1.BuildInteractiveCommandResponse, error) {
	l := r.launch(req.GetSessionId(), req.GetModel(), req.GetEffort())
	l.SystemPrompt = strings.TrimSpace(req.GetAppendSystemPrompt())
	l.Policy = r.policy(req.GetUnattendedPermissionPolicy(), false, req.GetWorktreePath())
	args, err := l.argv(r.self, modeChat)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	input := req.GetInitialPrompt()
	if command := req.GetInitialCommand(); command != "" {
		input = "/" + strings.TrimLeft(command, "/$")
	}
	if input != "" {
		args = append(args, "--")
	}
	argv, err := loginshell.WrapInitialInput(r.loginShell, loginshell.Flags(r.loginShell), args, input, req.GetInitialInputPath())
	if err != nil {
		return nil, status.Errorf(codes.Internal, "write initial input: %v", err)
	}
	return &bossanovav1.BuildInteractiveCommandResponse{
		Argv:                            argv,
		ReadyMarker:                     readyMarker,
		CommandPrefix:                   "/",
		ConsumesInitialInput:            input != "",
		AppendSystemPromptSupport:       bossanovav1.AppendSystemPromptSupport_APPEND_SYSTEM_PROMPT_SUPPORT_IN_ARGV,
		CanConfirmDelivery:              input != "",
		CanConfirmDeliveryViaTranscript: input != "",
	}, nil
}

// optLaunch carries a run's launch through the shared runtime to buildArgv.
const optLaunch = "launch"

func (r *runner) buildArgv(in agentruntime.BuildArgvInput) []string {
	return loginshell.Wrap(r.loginShell, loginshell.Flags(r.loginShell), []string{r.self, modeRun, "--launch", in.Options[optLaunch]})
}

// startRun starts a run nobody watches and returns its chat id: the one it
// resumes, the caller's when it is a UUID, or a new one.
func (r *runner) startRun(ctx context.Context, req *bossanovav1.StartAgentRunRequest) (string, error) {
	id := firstNonEmpty(req.GetResumeId(), req.GetSessionId())
	if !agentsession.IsCanonicalUUID(id) {
		if req.GetResumeId() != "" {
			return "", fmt.Errorf("resume id %q is not a chat id", id)
		}
		id = uuid.NewString()
	}
	l := r.launch(id, req.GetModel(), req.GetEffort())
	l.Policy = r.policy(req.GetUnattendedPermissionPolicy(), true, req.GetWorkDir())
	encoded, err := json.Marshal(l)
	if err != nil {
		return "", fmt.Errorf("encode launch: %w", err)
	}
	key, err := r.StartWithOptions(ctx, req.GetWorkDir(), req.GetPlan(), nil, uuid.NewString(), req.GetLogPath(), withoutHook(req.GetExtraEnv()), map[string]string{optLaunch: string(encoded)})
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	r.runs[id] = key
	r.mu.Unlock()
	return id, nil
}

// withoutHook leaves out the credential bossd offers a run for reporting its
// questions: an unattended run has none, and its agent could read it.
func withoutHook(env map[string]string) map[string]string {
	env = maps.Clone(env)
	delete(env, "BOSS_HOOK_PORT")
	delete(env, "BOSS_HOOK_TOKEN")
	return env
}

// runKey maps a chat id to its latest run's process key.
func (r *runner) runKey(id string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return firstNonEmpty(r.runs[id], id)
}

// exitError is why a finished run failed, or nil. The run's last records say
// more than its exit code.
func (r *runner) exitError(id string) error {
	key := r.runKey(id)
	err := r.ExitError(key)
	lines := r.History(key)
	for i := len(lines) - 1; i >= 0; i-- {
		var rec state.Record
		if json.Unmarshal([]byte(lines[i].Text), &rec) != nil || rec.Kind != state.RecordTurnEnd {
			continue
		}
		return endError(*rec.End)
	}
	return err
}

func endError(end state.TurnEnd) error {
	switch {
	case end.IsLimited:
		limit := agenterr.ErrUsageLimited{}
		if end.ResetsAt != nil {
			limit.ResetAt = *end.ResetsAt
		}
		return limit
	case end.Error != "":
		return errors.New(end.Error)
	case end.StopReason != "end_turn":
		return fmt.Errorf("the agent stopped early: %s", strings.ReplaceAll(end.StopReason, "_", " "))
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
