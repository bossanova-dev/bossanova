package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/recurser/bossd-plugin-acp/internal/client"
	"github.com/recurser/bossd-plugin-acp/internal/state"
	"github.com/recurser/bossd-plugin-acp/internal/terminal"
)

// The modes the binary runs in besides serving bossd.
const (
	modeChat = "chat"
	modeRun  = "run"
	// modeProbe prints what the agent offers and whether it is signed in.
	modeProbe = "probe"
)

// launch is what the plugin tells the client it starts.
type launch struct {
	StateDir     state.Dir     `json:"state_dir"`
	ChatID       string        `json:"chat_id"`
	Model        string        `json:"model,omitempty"`
	Effort       string        `json:"effort,omitempty"`
	Mode         string        `json:"mode,omitempty"`
	SystemPrompt string        `json:"system_prompt,omitempty"`
	Policy       client.Policy `json:"policy"`
}

// argv is the command that runs l.
func (l launch) argv(self, mode string) ([]string, error) {
	encoded, err := json.Marshal(l)
	if err != nil {
		return nil, fmt.Errorf("encode launch: %w", err)
	}
	return []string{self, mode, "--launch", string(encoded)}, nil
}

func runClient(ctx context.Context, mode string, args []string) error {
	flags := flag.NewFlagSet(mode, flag.ContinueOnError)
	encoded := flags.String("launch", "", "what to run, as JSON")
	if err := flags.Parse(args); err != nil {
		return err
	}
	var l launch
	if err := json.Unmarshal([]byte(*encoded), &l); err != nil {
		return fmt.Errorf("read launch: %w", err)
	}
	if mode == modeProbe {
		return probe(ctx, l.StateDir, os.Stdout)
	}
	opts, err := l.options()
	if err != nil {
		return err
	}
	switch mode {
	case modeChat:
		return terminal.Run(ctx, opts, strings.Join(flags.Args(), " "))
	case modeRun:
		return runOnce(ctx, opts, os.Stdin, os.Stdout)
	}
	return fmt.Errorf("unknown mode %q", mode)
}

// probe runs in a directory of its own, so the agent reads no repository's
// settings.
func probe(ctx context.Context, dir state.Dir, out io.Writer) error {
	agent, err := dir.Agent()
	if err != nil {
		return err
	}
	workDir, err := os.MkdirTemp("", "boss-acp-probe-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(workDir) }()
	p, err := client.Ask(ctx, dir, agent, workDir)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(p)
}

func (l launch) options() (client.Options, error) {
	agent, err := l.StateDir.Agent()
	if err != nil {
		return client.Options{}, err
	}
	chat, ok := l.StateDir.Chat(l.ChatID)
	if !ok {
		return client.Options{}, fmt.Errorf("invalid chat id %q", l.ChatID)
	}
	workDir, err := os.Getwd()
	if err != nil {
		return client.Options{}, err
	}
	return client.Options{
		Dir: l.StateDir, Chat: chat, Agent: agent, WorkDir: workDir,
		SystemPrompt: l.SystemPrompt, Model: l.Model, Effort: l.Effort, Mode: l.Mode, Policy: l.Policy,
	}, nil
}

// errRunFailed ends a run whose last line already says why.
var errRunFailed = errors.New("the run did not finish")

// runOnce sends the prompt on in, writes what happens to out as JSON lines and
// ends with the turn.
func runOnce(ctx context.Context, opts client.Options, in io.Reader, out io.Writer) error {
	prompt, err := io.ReadAll(in)
	if err != nil {
		return fmt.Errorf("read prompt: %w", err)
	}
	opts.Host = &streamHost{out: json.NewEncoder(out)}
	session, err := client.Start(ctx, opts)
	if err != nil {
		return err
	}
	stopped := context.AfterFunc(ctx, func() { session.Cancel(context.Background()) })
	defer stopped()
	end := session.Prompt(ctx, string(prompt))
	if err := session.Close(); err != nil {
		return err
	}
	if end.Error != "" || end.StopReason != "end_turn" {
		return errRunFailed
	}
	return nil
}

// streamHost is the host of a run nobody watches.
type streamHost struct {
	mu  sync.Mutex
	out *json.Encoder
}

func (h *streamHost) Show(r state.Record) {
	h.mu.Lock()
	defer h.mu.Unlock()
	_ = h.out.Encode(r)
}

func (h *streamHost) Ask(_ context.Context, _ string, q state.Question) (state.Answer, error) {
	return state.Answer{}, fmt.Errorf("nobody is here to answer: %s", q.Text)
}

func (h *streamHost) Run(context.Context, *exec.Cmd) error {
	return errors.New("nobody is here to sign in")
}
