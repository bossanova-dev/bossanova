package main

import (
	"testing"

	"github.com/recurser/bossalib/contract/plugin/plugin/agentrunnertest"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestAgentRunnerConformance(t *testing.T) {
	script := `case "$1" in
		mcp) echo '{"servers":[]}';;
		models) echo 'You are logged in with SuperGrok.';;
		agent) read -r _; printf '%s' "$BOSS_TEST_INIT";;
		*) exec sleep 60;; esac`
	t.Setenv("BOSS_TEST_INIT", acpInitialize)
	s, _ := newTestServer(t, WithCommandFactory(fakeGrok(script)))
	agentrunnertest.Run(t, agentrunnertest.Runner{
		Name:        pluginName,
		Client:      agentrunnertest.Serve(t, s),
		Unsupported: []string{bossanovav1.AgentRunnerService_ExportConversation_FullMethodName, bossanovav1.AgentRunnerService_ImportConversation_FullMethodName, bossanovav1.AgentRunnerService_PreflightHeadlessRun_FullMethodName},
	})
}
