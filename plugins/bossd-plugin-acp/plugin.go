package main

import (
	goplugin "github.com/hashicorp/go-plugin"
	"github.com/rs/zerolog"

	sharedplugin "github.com/recurser/bossalib/contract/plugin/plugin"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

func newAgentRunnerPlugin(logger zerolog.Logger, cfg config) *sharedplugin.AgentRunnerPlugin {
	return &sharedplugin.AgentRunnerPlugin{NewServer: func(*goplugin.GRPCBroker) bossanovav1.AgentRunnerServiceServer {
		return newServer(logger, cfg)
	}}
}
