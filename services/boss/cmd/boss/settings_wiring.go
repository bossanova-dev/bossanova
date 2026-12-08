package main

import (
	settingscli "github.com/recurser/boss/api/cli/settings"
	"github.com/recurser/boss/api/tui/settings"
	"github.com/recurser/boss/internal/adapter/daemonrpc"
)

// Security & access finds these on the router's client by type assertion, so
// a local daemon client that stopped satisfying them would silently hide the
// repo and device sections instead of failing to compile.
var (
	_ settings.RepoCloudClient = (*daemonrpc.LocalClient)(nil)
	_ settings.DevicesClient   = (*daemonrpc.LocalClient)(nil)
)

func newSettingsGroup() *settingscli.Group {
	return settingscli.New(settingscli.Options{
		TelemetryClient:             commandTelemetryClient,
		CaptureAuthChangedWithEmail: captureAuthChangedWithEmail,
		TelemetryEnabled:            commandTelemetryEnabled,
		DistinctID:                  commandDistinctID,
	})
}
