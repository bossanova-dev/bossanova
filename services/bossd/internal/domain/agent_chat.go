package domain

import (
	"time"

	"github.com/recurser/bossalib/models"
)

// AgentChatRole is the purpose a chat was created for. It is identity, set
// once at creation, unlike Title, which agents and operators rewrite freely.
// The zero value is the unknown role of a legacy row created before roles
// existed; it is stored as NULL.
type AgentChatRole string

const (
	AgentChatRoleUnknown  AgentChatRole = ""
	AgentChatRoleBuild    AgentChatRole = "build"
	AgentChatRoleRepair   AgentChatRole = "repair"
	AgentChatRoleVerify   AgentChatRole = "verify"
	AgentChatRoleOperator AgentChatRole = "operator"
	// AgentChatRoleCoordinator is an orchestrating chat. Like an operator chat,
	// automation never replaces it.
	AgentChatRoleCoordinator AgentChatRole = "coordinator"
)

// ParseAgentChatRole maps a stored or wire spelling onto a role. Anything it
// does not recognise is the unknown role, so a value written by a newer binary
// is treated with the caution owed to a legacy row rather than rejected.
func ParseAgentChatRole(s string) AgentChatRole {
	switch r := AgentChatRole(s); r {
	case AgentChatRoleBuild, AgentChatRoleRepair, AgentChatRoleVerify, AgentChatRoleOperator, AgentChatRoleCoordinator:
		return r
	case AgentChatRoleUnknown:
		return AgentChatRoleUnknown
	}
	return AgentChatRoleUnknown
}

// IsAgentOwned reports whether automation owns the chat: no operator is
// expected to be reading or typing into it, so automation may replace it once
// it has gone idle. Operator, coordinator and unknown chats are never
// agent-owned.
func (r AgentChatRole) IsAgentOwned() bool {
	switch r {
	case AgentChatRoleBuild, AgentChatRoleRepair, AgentChatRoleVerify:
		return true
	case AgentChatRoleOperator, AgentChatRoleCoordinator, AgentChatRoleUnknown:
		return false
	}
	return false
}

// AgentChat represents an agent conversation associated with a session.
type AgentChat struct {
	ID                string
	SessionID         string
	AgentSessionID    string  // Agent session UUID
	ProviderSessionID *string // Provider-owned resume/session UUID, nil when same as AgentSessionID or not discovered yet
	AgentName         string  // Agent plugin name (e.g. "claude", "opencode")
	Title             string
	DaemonID          string  // Originating daemon (empty = local)
	TmuxSessionName   *string // tmux session name for this chat (nil = no tmux)
	// StartError is set when the agent failed to start for this chat
	// (e.g. SendPlan timed out, ConfigureFinalizeHook returned error).
	// nil on the happy path; non-nil rows are preserved as historical
	// "attempted but never came up" entries so the chat list can show a
	// (failed to start) badge instead of silently swallowing the
	// attempt.
	StartError *string
	// AccountID binds the chat to a rotation account; nil/empty = the
	// system-default account 0 (no injected env, D9).
	AccountID *string
	// SubagentPool, SubagentAccountID and SubagentModel are the chat's own
	// subagent binding (models.SubagentBinding). A nil SubagentPool inherits the
	// session's binding, as a nil AccountID inherits its account; a pool of ""
	// is a chat whose subagents explicitly run on its main pool.
	SubagentPool      *string
	SubagentAccountID *string
	SubagentModel     string
	// Model is the per-chat agent model id. Empty string means "inherit the
	// agent CLI default" (BOS-381 moves model authority from the session to the
	// chat). bossd never enumerates valid models; the agent CLI validates it.
	Model string
	// Effort is the per-chat reasoning effort. Empty inherits the session's
	// effort for the session's agent, else the chat agent's configured default.
	Effort string
	// Role is the purpose the chat was created for; the zero value is a legacy
	// row whose purpose is unknown.
	Role AgentChatRole
	// ReclaimedAt and ReclaimReason are set when automation replaced this
	// agent-owned chat (repair reclaiming an idle one). Unlike StartError the
	// chat did run; nil means it was never replaced.
	ReclaimedAt   *time.Time
	ReclaimReason *string
	// TrashedAt is set when a human or agent moved the chat to its session's
	// trash; nil means it is not in the trash. Live store reads never return
	// a trashed chat.
	TrashedAt *time.Time
	CreatedAt time.Time
	// Seq is the store's insertion sequence (SQLite rowid). CreatedAt is stored
	// to the millisecond, so two chats can share it; Seq orders them. Zero for
	// a chat that was never read from the store.
	Seq int64
}

// OwnSubagentBinding returns the chat's own subagent binding and whether the
// chat has one. A chat without one runs on its session's.
func (c *AgentChat) OwnSubagentBinding() (models.SubagentBinding, bool) {
	if c == nil || c.SubagentPool == nil {
		return models.SubagentBinding{}, false
	}
	b := models.SubagentBinding{Pool: *c.SubagentPool, Model: c.SubagentModel}
	if c.SubagentAccountID != nil {
		b.AccountID = *c.SubagentAccountID
	}
	if b.Pool == "" {
		b = models.SubagentBinding{}
	}
	return b, true
}

// SubagentForReplacement is the subagent binding a chat that replaces this one
// is created with: nil when this chat inherits its session's binding, else a
// copy of its own, which is the zero binding for "own, explicitly empty". Every
// path that replaces a chat row (a fresh respawn after a switch, a relaunched
// dropped run) takes the binding from here, so the replacement runs where the
// chat ran. A nil chat inherits.
func (c *AgentChat) SubagentForReplacement() *models.SubagentBinding {
	own, ok := c.OwnSubagentBinding()
	if !ok {
		return nil
	}
	return &own
}

// OwnsProxyTarget reports whether the chat's failover-proxy target must be
// scoped to the chat rather than to its session: the chat carries its own
// account, or its own subagent pool. A session-scoped target resolves its main
// binding from the session row and its subagent binding from the session row
// too, so a chat whose subagent pool differs from the session's would send its
// subagents to the session's pool. A chat-scoped target reads both from the chat
// (and the session for whatever the chat does not own), so the main binding of a
// chat without an account of its own still follows the session's account. Every
// spawn, adopt and retarget path decides its target shape through this method.
func (c *AgentChat) OwnsProxyTarget() bool {
	if c == nil {
		return false
	}
	if c.AccountID != nil {
		return true
	}
	own, ok := c.OwnSubagentBinding()
	return ok && own.IsSet()
}

// IsRetired reports whether the chat's pane is gone for a reason bossd
// recorded and will not come back by itself: it never started, or automation
// replaced it. Such a row is history, not a live, parked or reachable chat.
func (c *AgentChat) IsRetired() bool {
	return (c.StartError != nil && *c.StartError != "") || c.ReclaimedAt != nil
}
