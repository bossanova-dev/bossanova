package ui

import (
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// View identifies which screen is currently active.
type View int

const (
	ViewHome View = iota
	ViewNewSession
	ViewAttach
	ViewChatPicker
	ViewRepoAdd
	ViewRepoList
	ViewRepoSettings
	ViewTrash
	ViewSettings
	ViewSessionSettings
	ViewLogin
	ViewBugReport
	ViewCron
	ViewCronForm
	ViewOnboarding
	// ViewAgentAccounts is appended at the END of the const block so existing iota
	// values do not shift (BOS-265).
	ViewAgentAccounts
	// ViewAgentAccountEdit is the per-account inline-edit form (label/status/priority)
	// reached from the accounts list (BOS-266). Appended after ViewAgentAccounts to
	// preserve existing iota values.
	ViewAgentAccountEdit
	// ViewAgentAccountRegister is the native add-account flow for Claude and Codex
	// (BOS-267), launched by [a] from the accounts list. Appended at the END of
	// the const block so existing iota values do not shift.
	ViewAgentAccountRegister
	// ViewGeneralSettings is the general (global) settings list reached from the
	// Settings hub (BOS-511). Appended at the END of the const block so existing
	// iota values do not shift.
	ViewGeneralSettings
	// ViewReviewQueue is appended at the END to preserve existing view values.
	ViewReviewQueue
	// ViewChatTrash lists one session's deleted chats, reached with [u] from
	// the chat picker. Appended at the END to preserve existing view values.
	ViewChatTrash
	ViewRepoSetup
	// ViewSecurityAccess is Settings › Security & access, reached from the
	// Settings hub.
	ViewSecurityAccess
	ViewDeviceJoinPrompt
	// ViewRecoveryPrompt asks the person to set up a recovery phrase while
	// their verified roster has none (BOS-3019).
	ViewRecoveryPrompt
	// ViewAddAgent is Settings › Add agent, reached from the Settings hub.
	ViewAddAgent
)

// switchViewMsg requests the app to switch to a different view.
type SwitchViewMsg struct {
	RepoID         string
	View           View
	SessionID      string           // used for ViewAttach, ViewChatPicker and ViewChatTrash
	ResumeID       string           // Claude Code session UUID to resume (ViewAttach only)
	ChatID         string           // agent session ID of the chat to select once the list loads (ViewChatPicker only)
	AgentName      string           // optional per-chat agent override (ViewAttach only); empty = inherit session
	Pool           string           // optional pool for a new chat's main agent (ViewAttach only); empty = follow the session
	SubagentPool   *string          // optional pool for a new chat's subagents (ViewAttach only); nil = follow the session, a pointer to "" = the chat's own main pool
	ArmedNote      string           // what a waiting chat is parked on, shown while launching (ViewAttach only)
	ReturnView     View             // optional view to return to when the target view is cancelled
	FirstRepo      bool             // true when add-repo was opened from the zero-repo home empty state (return home on cancel)
	Account        *pb.AgentAccount // selected account carrier for ViewAgentAccountEdit (BOS-266)
	AgentAccountID string           // agent account to select once the list loads (ViewAgentAccounts only)
	// ReauthAccountID switches ViewAgentAccountRegister into in-place
	// reauthentication for that account instead of adding a new one
	// (BOS-1142): the provider chooser is skipped and the flow replaces the
	// existing row's credential. ReauthProvider selects the matching provider
	// reauth flow (e.g. "codex", "grok").
	ReauthAccountID string
	ReauthProvider  string
	// JoinRequestID selects a pending join request on ViewSecurityAccess when
	// opened from the device-join approval pop-up.
	JoinRequestID string
}

type RepoAddCompletedMsg struct {
	Repos       []*pb.Repo
	Err         error
	HighlightID string
}
