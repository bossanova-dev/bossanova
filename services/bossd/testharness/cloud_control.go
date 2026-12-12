package testharness

import (
	"context"

	"github.com/recurser/bossalib/kit/config"
)

// Realtime fixtures opt in to cloud control so their payloads drive session events.
type realtimeCloudControl struct{}

func (realtimeCloudControl) Mode() config.CloudControlMode { return config.CloudControlFull }

func (p realtimeCloudControl) RepoMode(context.Context, string) (config.CloudControlMode, config.CloudControlSource) {
	return p.Mode(), config.CloudControlSourceMachine
}

func (p realtimeCloudControl) TerminalPolicy(ctx context.Context, id string) (config.CloudControlMode, config.CloudTerminalsMode) {
	mode, _ := p.RepoMode(ctx, id)
	return mode, config.CloudTerminalsAny
}

func (realtimeCloudControl) EncryptionRequired() bool { return true }
