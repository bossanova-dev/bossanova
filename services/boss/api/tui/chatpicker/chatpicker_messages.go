package chatpicker

// Message types and the confirm-mode enum for the chat picker. Split out of
// chatpicker.go (BOS-527); the declarations are unchanged.

import (
	"time"

	tea "charm.land/bubbletea/v2"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// chatPickerReply wraps a chat picker fetch result with the session it was
// fetched for; see Model.reply.
type chatPickerReply struct {
	sessionID string
	msg       tea.Msg
}

// SessionMsg carries a session fetched via RPC for the chat picker.
type SessionMsg struct {
	Session *pb.Session
}

// ErrMsg signals a fetch error in the chat picker.
type ErrMsg struct {
	Err error
}

// ChatsListedMsg carries the result of listing chats via RPC,
// along with daemon-side heartbeat statuses for cross-instance display.
type ChatsListedMsg struct {
	Chats            []*pb.AgentChat
	DaemonStatuses   map[string]string    // agent_session_id → status string
	DaemonLastOutput map[string]time.Time // agent_session_id → last PTY output time
	// daemonWaitingReasons maps agent_session_id → why the chat is parked on an
	// external event (BOS-668), e.g. "awaiting checks_passed_ready on
	// acme/widget#123". Only waiting chats appear.
	DaemonWaitingReasons map[string]string
	// daemonPhases carries the skill-reported working phase from status polling.
	DaemonPhases map[string]string
	Err          error
}

// chatTitlesBackfilledMsg carries updated titles for chats that were "New chat".
type chatTitlesBackfilledMsg struct {
	updates map[string]string // agent_session_id -> title
}

// RefreshMsg carries refreshed session + daemon statuses for polling.
type RefreshMsg struct {
	Chats                []*pb.AgentChat
	ChatsListed          bool
	ChatsGen             uint64
	Session              *pb.Session
	DaemonStatuses       map[string]string
	DaemonLastOutput     map[string]time.Time
	DaemonWaitingReasons map[string]string
	// daemonPhases carries the skill-reported working phase from status polling.
	DaemonPhases map[string]string
}

// armedCallbacksMsg carries the armed GitHub callback per waiting chat
// (BOS-1517), keyed by agent_session_id, plus the waiting set it was fetched
// for so a reply that no longer matches can be discarded.
type armedCallbacksMsg struct {
	byChat map[string]listedCallbacks
	keys   []waitKey
	// failed reports that at least one chat's lookup errored.
	failed bool
}

// chatDeletedMsg signals that a chat was deleted (or failed to delete).
type chatDeletedMsg struct {
	agentSessionID string
	err            error
}

// chatRenamedMsg carries the result of an inline [r]ename (BOS-836).
// previousTitle is the title the row held before the optimistic update, so a
// failed RPC can put it back rather than leaving the list showing a name the
// daemon rejected.
type chatRenamedMsg struct {
	agentSessionID string
	title          string
	previousTitle  string
	err            error
}

// newTabResultMsg carries the result of an async openInNewTab call.
type newTabResultMsg struct {
	err error
}

type repoWebLink struct {
	provider string
	url      string
}

type repoWebLinkMsg struct {
	link repoWebLink
	// repoID and prNumber tag the session state this link was computed for, so
	// the handler can discard a slow in-flight fetch (e.g. one started before a
	// PR existed) that resolves after a newer fetch already installed the right
	// link.
	repoID   string
	prNumber int
}

type webOpenResultMsg struct {
	err error
}

// MergeResultMsg carries the result of the view's async operator merge.
// SessionID tags the session this merge was issued for so a completion that
// resolves after the user navigated to a different session is discarded rather
// than acted on.
type MergeResultMsg struct {
	SessionID string
	// Text is the result line: what merged, or how long the operator waits.
	Text string
	// Unsettled marks a merge whose call ended without bossd's answer, so
	// whether it landed is settled by a later session poll.
	Unsettled bool
	Err       error
}

// ArchiveResultMsg carries the result of an async ArchiveSession RPC call.
// sessionID tags the session this archive was issued for so a completion that
// resolves after the user navigated to a different session is discarded rather
// than acted on.
type ArchiveResultMsg struct {
	SessionID string
	Err       error
	// deferred reports that the daemon accepted the archive but is holding it
	// until every chat in the session is idle (BOS-1380). The session is not
	// archived yet; its row renders "archiving" from the daemon's
	// archive_pending, which clears if the pending archive is cancelled.
	Deferred bool
}

// confirmKind identifies which destructive action a y/n confirmation prompt
// is gating. Stored as a plain enum on the model (NOT a pointer/closure) so it
// is safe under Bubble Tea's value-copy of models between updates.
type confirmKind int

const (
	confirmNone confirmKind = iota
	confirmDelete
	confirmMerge
	confirmArchive
	confirmSwitch       // switch-account against a mid-turn (WORKING) chat
	confirmDiscardFiles // archive a session whose files exist nowhere else
)

// wakeResultMsg carries the result of an async WakeChat RPC call.
type wakeResultMsg struct {
	agentSessionID string
	resp           *pb.WakeChatResponse
	err            error
}

// switchAccountsLoadedMsg carries the accounts fetched for the switch-account
// picker (BOS-171), scoped to the target chat's provider (agent name). A load
// error is non-fatal: the picker still opens with just the unmanaged row so the
// operator can at least switch to account 0.
type switchAccountsLoadedMsg struct {
	accounts []*pb.AgentAccount
	err      error
}

// SwitchAgentAccountResultMsg carries the result of an async SwitchSessionAgentAccount
// RPC call (BOS-171: stop → swap → resume under the chosen account).
type SwitchAgentAccountResultMsg struct {
	Resp *pb.SwitchSessionAgentAccountResponse
	Err  error
}
