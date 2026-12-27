package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/recurser/bossalib/contract/plugin/childenv"
	"github.com/recurser/bossalib/contract/plugin/loginshell"
	"github.com/recurser/bossalib/contract/plugin/prtitle"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"

	"github.com/recurser/bossd-plugin-acp/internal/client"
	"github.com/recurser/bossd-plugin-acp/internal/state"
)

const (
	oneShotWaitDelay = 5 * time.Second
	// titleTimeout stays under bossd's 30-second plugin RPC budget.
	titleTimeout = 28 * time.Second
)

// runSelf runs one short client mode and returns what it prints. extraEnv is
// secret and never logged.
func (r *runner) runSelf(ctx context.Context, mode string, l launch, workDir string, stdin io.Reader, extraEnv map[string]string) ([]byte, error) {
	args, err := l.argv(r.self, mode)
	if err != nil {
		return nil, err
	}
	argv := loginshell.Wrap(r.loginShell, loginshell.Flags(r.loginShell), args)
	// #nosec G204 -- this binary, through the operator's login shell
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir, cmd.Stdin, cmd.WaitDelay = workDir, stdin, oneShotWaitDelay
	cmd.Env = childenv.Build(os.Environ(), childenv.ForPlugin(r.agent.Name, strings.Split(os.Getenv(childenv.PassthroughEnvVar), ",")))
	for k, v := range extraEnv {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.Bytes(), fmt.Errorf("%s: %w: %s", mode, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

func (r *runner) probe(ctx context.Context) (client.Probe, error) {
	out, err := r.runSelf(ctx, modeProbe, launch{StateDir: r.dir}, "", nil, nil)
	if err != nil {
		return client.Probe{}, err
	}
	var p client.Probe
	// A login shell may print something of its own first.
	lines := bytes.Split(bytes.TrimSpace(out), []byte("\n"))
	if err := json.Unmarshal(lines[len(lines)-1], &p); err != nil {
		return client.Probe{}, fmt.Errorf("decode probe: %w", err)
	}
	return p, nil
}

// suggestPRTitle asks the agent for a title in one turn that may change
// nothing, in a chat that is thrown away.
func (r *runner) suggestPRTitle(ctx context.Context, req *bossanovav1.SuggestPRTitleRequest) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, titleTimeout)
	defer cancel()
	l := r.launch(uuid.NewString(), "", "")
	l.Policy = client.Policy{NobodyWatches: true}
	if chat, ok := r.dir.Chat(l.ChatID); ok {
		defer func() { _ = chat.Remove() }()
	}
	out, err := r.runSelf(ctx, modeRun, l, req.GetWorkDir(), strings.NewReader(prtitle.Prompt(req)), req.GetExtraEnv())
	if err != nil {
		return "", err
	}
	return prtitle.Clean(lastReply(out)), nil
}

// lastReply is the last message in a run's output.
func lastReply(out []byte) string {
	message, reply := "", ""
	for line := range bytes.Lines(out) {
		var rec state.Record
		if json.Unmarshal(line, &rec) != nil || rec.Kind != state.RecordReply {
			continue
		}
		if rec.Message != message {
			message, reply = rec.Message, ""
		}
		reply += rec.Text
	}
	return reply
}

// models are what the agent offers, each with the efforts the current model
// takes. The setting pinned for the agent is its default.
func (r *runner) models(o state.Options) []*bossanovav1.AgentModel {
	efforts := make([]string, 0, len(o.Efforts))
	for _, e := range o.Efforts {
		if e.ID != "default" {
			efforts = append(efforts, e.ID)
		}
	}
	defaultEffort := ""
	if slices.Contains(efforts, r.effort) {
		defaultEffort = r.effort
	}
	out := make([]*bossanovav1.AgentModel, 0, len(o.Models))
	for _, m := range o.Models {
		out = append(out, &bossanovav1.AgentModel{
			Id: m.ID, DisplayName: firstNonEmpty(m.Name, m.ID), Description: m.Description,
			SupportedEfforts: efforts, DefaultEffort: defaultEffort,
			IsDefault: m.ID == firstNonEmpty(r.model, o.DefaultModel),
		})
	}
	return out
}
