package main

import (
	"testing"

	"github.com/recurser/bossalib/contract/plugin/plugin/agentrunnertest"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestAgentRunnerConformance(t *testing.T) {
	s := newTestServer(t, "signed-in")
	agentrunnertest.Run(t, agentrunnertest.Runner{
		Name:   s.runner.agent.Name,
		Client: agentrunnertest.Serve(t, s),
		Unsupported: []string{
			bossanovav1.AgentRunnerService_ExportConversation_FullMethodName, bossanovav1.AgentRunnerService_ImportConversation_FullMethodName,
			bossanovav1.AgentRunnerService_PreflightHeadlessRun_FullMethodName,
			bossanovav1.AgentRunnerService_ProbeRateLimit_FullMethodName,
			bossanovav1.AgentRunnerService_MaterializeAgentAccount_FullMethodName,
			bossanovav1.AgentRunnerService_DescribeMCPSurface_FullMethodName,
		},
	})
}
