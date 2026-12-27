package agent

import (
	"context"
	"errors"
)

var (
	_ Runner                          = NoopRunner{}
	_ RoutingRunner                   = NoopRunner{}
	_ HeadlessLaunchOptionsDispatcher = NoopRunner{}
)

var errNoAgentPlugin = errors.New("no AgentRunner plugin loaded; install bossd-plugin-claude or bossd-plugin-codex (or another agent runner) and restart")

// NoopRunner runs nothing: a daemon with no agent at all, for the tests that need one.
type NoopRunner struct{}

func (NoopRunner) Start(_ context.Context, _, _ string, _ *string, _, _, _ string, _ map[string]string) (string, error) {
	return "", errNoAgentPlugin
}

func (NoopRunner) Stop(_ string) error           { return errNoAgentPlugin }
func (NoopRunner) IsRunning(_ string) bool       { return false }
func (NoopRunner) ExitError(_ string) error      { return nil }
func (NoopRunner) History(_ string) []OutputLine { return nil }

func (NoopRunner) Subscribe(_ context.Context, _ string) (<-chan OutputLine, error) {
	return nil, errNoAgentPlugin
}

func (NoopRunner) StartByAgent(_ context.Context, _, _, _ string, _ *string, _, _, _ string, _ map[string]string) (string, error) {
	return "", errNoAgentPlugin
}

func (NoopRunner) StartByAgentWithHeadlessLaunchOptions(_ context.Context, _, _, _ string, _ *string, _, _, _ string, _ map[string]string, _ HeadlessLaunchOptions) (string, error) {
	return "", errNoAgentPlugin
}

func (NoopRunner) StopByAgent(_ context.Context, _, _ string) error { return errNoAgentPlugin }

func (NoopRunner) IsRunningByAgent(_, _ string) bool { return false }
