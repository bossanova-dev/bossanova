// Package plugin provides shared plugin constants used by both the daemon
// (host) and plugin binaries. These values must match for the go-plugin
// handshake to succeed.
package plugin

import (
	"os"

	goplugin "github.com/hashicorp/go-plugin"
)

// Handshake constants — both sides must agree on these.
//
// MagicCookieValue is generated fresh per daemon startup (see
// services/bossd/internal/plugin.Host.Start) and propagated to the plugin
// subprocess via the env var named by MagicCookieKey. Plugins pick it up
// through NewHandshakeForPlugin. A per-startup random value means a long-
// lived static secret can't be recovered from a crashed process image or
// stale env dump; it does not by itself authenticate peers (the go-plugin
// handshake's primary defense is still that the subprocess's gRPC address
// is only sent to the parent over the inherited stdout pipe).
const (
	// ErrorTrackingDSNEnvVar is stamped exclusively by bossd after tracking initializes.
	ErrorTrackingDSNEnvVar = "BOSS_ERROR_TRACKING_DSN"
	// EnvironmentEnvVar identifies the daemon's resolved deployment environment.
	EnvironmentEnvVar = "BOSS_ENV"

	// ProtocolVersionV1 is the protocol used before managed MCP fields moved
	// from protobuf tags 9/10. Keep it named so compatibility decisions are
	// explicit; new binaries must not negotiate it because v1 silently drops
	// the managed MCP configuration with an old counterpart.
	ProtocolVersionV1 = 1

	// ProtocolVersionV2 is the protocol that protected the managed MCP fields
	// whose original protobuf tags remain permanently reserved. New binaries
	// must not negotiate it either: a v2 counterpart predates the
	// security-bearing fields v3 protects and silently ignores them.
	ProtocolVersionV2 = 2

	// ProtocolVersionV3 protects the
	// repo-trust fields (BOS-1562): project_trust on BuildInteractiveCommand,
	// StartAgentRun, PreflightHeadlessRun and DescribeMCPSurface, and
	// SuggestPRTitleRequest.extra_env. A v2 plugin drops them unread, so an
	// untrusted repo's worktree would keep a stale Codex trust entry and a
	// PR-title one-shot would run under the daemon's ambient environment.
	ProtocolVersionV3 = 3

	// ProtocolVersionV4 renames the AgentRunnerService start RPC to
	// StartAgentRun. A v3 counterpart must fail at the handshake rather than
	// returning Unimplemented for every session start.
	ProtocolVersionV4 = 4

	// ProtocolVersionV5 renames MaterializeAccount to MaterializeAgentAccount
	// (BOS-1784). A v4 counterpart must fail at the handshake rather than
	// returning Unimplemented for managed-account credential materialization.
	ProtocolVersionV5 = 5

	// ProtocolVersion 6 requires HostService.ListSessions to carry the session
	// automation flag. A v5 host omits it, making every session appear paused.
	ProtocolVersion = 6
	MagicCookieKey  = "BOSSANOVA_PLUGIN"
)

// Plugin type names used as keys in the go-plugin PluginSet.
const (
	PluginTypeTaskSource  = "task_source"
	PluginTypeWorkflow    = "workflow"
	PluginTypeAgentRunner = "agent_runner"
)

// BrokerID constants identify the broker channel each plugin type uses to
// expose host-side services back to the daemon. Plugin types that don't
// share a process can reuse the same ID; types that may be loaded
// alongside each other in the same plugin host MUST have distinct IDs to
// avoid yamux stream collisions.
//
// AgentRunner specifically may run alongside TaskSource (e.g. linear) and
// Workflow (e.g. repair) in the same daemon, so it gets its own ID.
const (
	BrokerIDTaskSourceHostService  uint32 = 1
	BrokerIDWorkflowHostService    uint32 = 1
	BrokerIDAgentRunnerHostService uint32 = 2
)

// NewHandshakeForPlugin returns the HandshakeConfig that a plugin subprocess
// should pass to goplugin.Serve. MagicCookieValue is sourced from the env
// var set by the daemon; if the plugin is run directly (no env var), we
// substitute a non-empty sentinel so go-plugin's server emits its
// "not meant to be executed directly" message instead of "Misconfigured
// ServeConfig" — the latter reads like a plugin bug and sends developers
// down the wrong rabbit hole.
func NewHandshakeForPlugin() goplugin.HandshakeConfig {
	val := os.Getenv(MagicCookieKey)
	if val == "" {
		val = "__unset__"
	}
	return goplugin.HandshakeConfig{
		ProtocolVersion:  ProtocolVersion,
		MagicCookieKey:   MagicCookieKey,
		MagicCookieValue: val,
	}
}
