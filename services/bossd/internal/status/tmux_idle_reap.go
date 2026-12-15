package status

import (
	"context"
	"time"

	"github.com/recurser/bossd/internal/domain"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/adapter/tmux"
	"github.com/recurser/bossd/internal/agent"
)

// Reasons attached to an idle-reap decision (BOS-886). They are separate
// constants from the orphan reasons above, not shared ones, because a strike is
// keyed by name AND reason: sharing a string would let an orphan sighting and
// an idle sighting confirm each other.
const (
	reasonFinishedNotAgentOwned        = "finishedNotAgentOwned"
	reasonFinishedWithinGrace          = "finishedWithinGrace"
	reasonFinishedDeliveryPending      = "finishedDeliveryPending"
	reasonFinishedDeliveryUnknown      = "finishedDeliveryUnknown"
	reasonFinishedProgressWait         = "finishedProgressWait"
	reasonFinishedProgressWaitUnknown  = "finishedProgressWaitUnknown"
	reasonFinishedAttentionUnknown     = "finishedAttentionUnknown"
	reasonFinishedAttentionNotWaiting  = "finishedAttentionNotWaiting"
	reasonFinishedAttentionWithinGrace = "finishedAttentionWithinGrace"
	reasonFinishedIdle                 = "finishedIdle"
	reasonFinishedWaitingOnHuman       = "finishedWaitingOnHuman"
	reasonTerminalNoTrackerEntry       = "terminalNoTrackerEntry"
	reasonTerminalChatWorking          = "terminalChatWorking"
	reasonTerminalOperatorQuestion     = "terminalOperatorQuestion"
	reasonTerminalWithinGrace          = "terminalWithinGrace"
	reasonTerminalDeliveryPending      = "terminalDeliveryPending"
	reasonTerminalDeliveryUnknown      = "terminalDeliveryUnknown"
	reasonTerminalSession              = "terminalSession"
	reasonTerminalFreshPane            = "terminalFreshPane"
	reasonIdleUnresolvedName           = "idleUnresolvedName"
	reasonIdleNoTrackerEntry           = "idleNoTrackerEntry"
	reasonIdleStatusNotIdle            = "idleStatusNotIdle"
	reasonIdleNoOutputClock            = "idleNoOutputClock"
	reasonIdleWithinWindow             = "idleWithinWindow"
	reasonIdleAttachedClient           = "idleAttachedClient"
	reasonIdleNoResumeSessionID        = "idleNoResumeSessionID"
	reasonIdleTranscriptOracle         = "idleTranscriptOracleMissing"
	reasonIdleTranscriptMissing        = "idleTranscriptMissing"
	reasonIdleFirstStrike              = "idleFirstStrike"
	reasonIdleTooLong                  = "idleTooLong"
)

// freshPaneGrace is the youngest a pane in a terminal session may be and still
// be reaped. The terminal grace measures quiet since the chat's last output,
// but a pane that has only just booted has had no chance to produce any: a chat
// opened (or woken by a send) in a closed session, which has no way to reopen,
// would otherwise be killed within a minute of its first message. It is
// measured from the pane's own creation, so a chat re-spawned by a later send
// is protected afresh.
const freshPaneGrace = 5 * time.Minute

// freshTerminalPane reports the age of a pane in a terminal session that is
// still inside freshPaneGrace; zero creation time (unknown) is never fresh.
func freshTerminalPane(policy reapPolicy, created, now time.Time) (time.Duration, bool) {
	if policy != policyTerminal || created.IsZero() {
		return 0, false
	}
	age := now.Sub(created)
	return age, age < freshPaneGrace
}

type reapPolicy string

const (
	policyFinishedWait reapPolicy = "finishedWait"
	policyLongIdle     reapPolicy = "longIdle"
	policyTerminal     reapPolicy = "terminal"
)

// terminalStatusKeeps names why a terminal session's chat is kept for its
// status. Such a session may reclaim an agent's parked question or usage
// banner, but never a chat still doing work, nor a dialog in an operator or
// coordinator chat: that one waits on the operator by definition (an
// orchestrator asks from question chats in its own, often closed, session).
func terminalStatusKeeps(ev *idleReapEvidence) (string, bool) {
	if ev.entry.Status == pb.ChatStatus_CHAT_STATUS_WORKING {
		return reasonTerminalChatWorking, true
	}
	role := ev.owner.chat.Role
	operatorFacing := role == domain.AgentChatRoleOperator || role == domain.AgentChatRoleCoordinator
	if ev.entry.Status == pb.ChatStatus_CHAT_STATUS_QUESTION && operatorFacing {
		return reasonTerminalOperatorQuestion, true
	}
	return "", false
}

func policyForOwner(owner *chatOwner) reapPolicy {
	if owner != nil && owner.session != nil && (owner.session.State == machine.Merged || owner.session.State == machine.Closed || owner.session.ArchivedAt != nil) {
		return policyTerminal
	}
	return policyLongIdle
}

// idleReapDefaultAgent is the registry key a chat row persisted before
// AgentName existed resolves to, mirroring the server package's
// liveTranscriptOracle.
const idleReapDefaultAgent = "claude"

// TranscriptOracle answers "could this chat still be resumed with its history
// intact?". It is the same narrow surface the chat-spawn path uses; the reaper
// needs it because reaping a chat whose transcript is gone destroys context
// rather than reclaiming memory (BOS-886 D5).
type TranscriptOracle interface {
	TranscriptExists(ctx context.Context, agentName, workDir, agentSessionID string) bool
}

// NewAgentTranscriptOracle builds the production oracle over the daemon's
// AgentRunner plugin registry. A nil or empty registry, an unknown agent name,
// or an RPC error all answer false — which on this path means "keep", so the
// unreachable-plugin case under-reaps rather than reaping blind.
func NewAgentTranscriptOracle(clients map[string]agent.RunnerClient) TranscriptOracle {
	return agentTranscriptOracle{clients: clients}
}

type agentTranscriptOracle struct {
	clients map[string]agent.RunnerClient
}

func (o agentTranscriptOracle) TranscriptExists(ctx context.Context, agentName, workDir, agentSessionID string) bool {
	if o.clients == nil {
		return false
	}
	name := agentName
	if name == "" {
		name = idleReapDefaultAgent
	}
	client, ok := o.clients[name]
	if !ok {
		return false
	}
	resp, err := client.TranscriptExists(ctx, &pb.TranscriptExistsRequest{
		WorkDir:        workDir,
		AgentSessionId: agentSessionID,
	})
	if err != nil || resp == nil {
		return false
	}
	return resp.GetExists()
}

// killChatFunc is the idle path's destructive seam. It is deliberately NOT
// killSessionFunc: an idle reap must clear the chat's pane pointer as part of
// the teardown (BOS-886 D8), and that ordering plus its error contract live in
// the session package's canonical routine, which this reaches through a
// function value rather than an import (D9 — session already imports status, so
// importing back would be a cycle).
//
// A nil seam means the idle path is inert: candidates are still classified and
// logged, but nothing is killed.
//
// paneName is the pane THIS sweep classified, not one the teardown re-derives:
// resolveChatOwners resolves a chat by either of its two name legs, so passing
// the proven name is what keeps the destructive call bound to the identity the
// policy was judged against.
type killChatFunc func(ctx context.Context, sessionID, agentSessionID, paneName string) error

// chatOwner is the single chat a live pane name provably belongs to, together
// with the session that gives it a worktree.
type chatOwner struct {
	chat    *domain.AgentChat
	session *models.Session
}

// resolveChatOwners maps a pane name to the ONE chat row that owns it, and
// drops every name that more than one row could claim (BOS-886 D1).
//
// This is the inversion the feature turns on. accountedFor assembles a
// PROTECTIVE set, and its comment explicitly licenses 8-character truncation
// collisions because a collision there can only spare an orphan. Here the same
// names become an IDENTIFICATION map, where a collision would kill the wrong
// pane — so the licence is withdrawn: a name claimed by two distinct rows, or
// by any session-level row, resolves to nothing and is kept.
//
// Session-level panes are counted as claimants precisely so they cannot be
// reaped. tmux.SessionName and tmux.ChatSessionName both emit
// "boss-{repo8}-{id8}", so a name alone does not say which kind of row minted
// it; a legacy session pane has no chat, no reported status and no output
// clock, and inferring "no tracker entry ⇒ never produced output ⇒ idle" from
// that absence is exactly the mistake D1 forbids.
//
// Both the recorded pointer and the recomputed name are claimed, mirroring
// accountedFor's legs: StartTmuxChat creates the pane well before it persists
// the name, so the recorded pointer alone would leave a live chat's pane
// unresolvable for the whole creation window.
func resolveChatOwners(sessions []*models.Session, chats []*domain.AgentChat) map[string]*chatOwner {
	sessionByID := make(map[string]*models.Session, len(sessions))
	// claims maps a pane name to the distinct rows claiming it, keyed by a
	// namespaced row id so two claims from the SAME row (its recorded pointer
	// and its recomputed name) collapse to one rather than reading as a
	// collision. A nil value marks a session-level claim.
	claims := make(map[string]map[string]*chatOwner)
	claim := func(name, key string, owner *chatOwner) {
		if name == "" {
			return
		}
		byRow, ok := claims[name]
		if !ok {
			byRow = make(map[string]*chatOwner, 1)
			claims[name] = byRow
		}
		byRow[key] = owner
	}

	for _, s := range sessions {
		if s == nil || s.ID == "" {
			continue
		}
		sessionByID[s.ID] = s
		key := "session:" + s.ID
		if s.TmuxSessionName != nil {
			claim(*s.TmuxSessionName, key, nil)
		}
		if s.RepoID != "" {
			claim(tmux.SessionName(s.RepoID, s.ID), key, nil)
		}
	}

	for _, c := range chats {
		if c == nil || c.ID == "" {
			continue
		}
		sess := sessionByID[c.SessionID]
		key := "chat:" + c.ID
		owner := &chatOwner{chat: c, session: sess}
		if c.TmuxSessionName != nil {
			claim(*c.TmuxSessionName, key, owner)
		}
		if sess != nil && sess.RepoID != "" && c.AgentSessionID != "" {
			claim(tmux.ChatSessionName(sess.RepoID, c.AgentSessionID), key, owner)
		}
	}

	out := make(map[string]*chatOwner, len(claims))
	for name, byRow := range claims {
		if len(byRow) != 1 {
			continue
		}
		for _, owner := range byRow {
			if owner != nil {
				out[name] = owner
			}
		}
	}
	return out
}

// idleReapEvidence is everything the eligibility predicate is allowed to look
// at. Assembling it is the sweep's job; judging it is this file's, so the
// policy is testable without tmux, a database, a plugin or a clock.
type idleReapEvidence struct {
	deliveryPending  func() (bool, error)
	progressWait     func() (bool, error)
	sessionAttention func() (*pb.SessionAttention, error)
	attentionKind    pb.AttentionKind
	owner            *chatOwner

	// entry is the tracker's record for this chat, or nil. Nil covers both
	// "never polled" and "polled too long ago to trust" — Tracker.Get evicts
	// past its staleness threshold — and both mean UNKNOWN, never idle
	// (BOS-886 D2, mirroring the repair displacement predicate, which likewise
	// refuses on absent tracker evidence).
	entry *Entry

	// transcriptPresent is consulted ONLY after every cheaper gate has passed,
	// because answering it costs a plugin RPC per candidate. A nil probe fails
	// closed: an oracle that could not be wired keeps the pane.
	transcriptPresent func() bool

	// resumeSessionID is resolved once at evidence assembly, using the same
	// resolver a wake uses: ProviderSessionID when populated, AgentSessionID
	// otherwise. The predicate and probe must not derive this independently.
	resumeSessionID string

	// attachedClients is tmux's own session_attached count. A quiet human
	// reading an attached pane can produce no output for the full idle window;
	// that is still a live pane, so it keeps before any transcript RPC.
	attachedClients int
}

// evaluateIdleReap decides whether one resolved pane may be reaped for
// idleness. It can only ever spare a pane relative to the gate before it, and
// every branch returns the reason an operator will read in the sweep log.
//
// idleFor is the observed idle age, returned even when the answer is keep so a
// dry run can show the clock (D10: that clock restarts with the daemon, and an
// operator staring at a reaper that never fires needs to see the truncation
// rather than guess at it).
func evaluateIdleReap(ev *idleReapEvidence, now time.Time, threshold time.Duration, policy reapPolicy) (reap bool, reason string, idleFor time.Duration) {
	if ev.owner == nil || ev.owner.chat == nil || ev.owner.session == nil {
		return false, reasonIdleUnresolvedName, 0
	}
	if policy == policyFinishedWait && !ev.owner.chat.Role.IsAgentOwned() {
		return false, reasonFinishedNotAgentOwned, 0
	}
	if ev.entry == nil {
		if policy == policyTerminal {
			return false, reasonTerminalNoTrackerEntry, 0
		}
		return false, reasonIdleNoTrackerEntry, 0
	}

	// Long-idle reaping requires IDLE; terminal sessions reclaim more.
	if policy == policyTerminal {
		if reason, keep := terminalStatusKeeps(ev); keep {
			return false, reason, 0
		}
	} else if ev.entry.Status != pb.ChatStatus_CHAT_STATUS_IDLE {
		return false, reasonIdleStatusNotIdle, 0
	}

	// D3, second conjunct, from the RAW output clock. Tracker.Liveness's
	// spinner-normalized "substantive output" timestamp must not be used here:
	// it deliberately ignores spinner frames, so a pane whose agent is actively
	// spinning would age past the window and be reaped mid-work. Trusting the
	// raw clock instead under-reaps a pure spinner forever, which is the safe
	// direction.
	if ev.entry.LastOutputAt.IsZero() {
		return false, reasonIdleNoOutputClock, 0
	}
	idleFor = now.Sub(ev.entry.LastOutputAt)
	if idleFor < threshold {
		if policy == policyTerminal {
			return false, reasonTerminalWithinGrace, idleFor
		}
		if policy == policyFinishedWait {
			return false, reasonFinishedWithinGrace, idleFor
		}
		return false, reasonIdleWithinWindow, idleFor
	}

	// An attached operator always keeps the pane, under either policy.
	if ev.attachedClients > 0 {
		return false, reasonIdleAttachedClient, idleFor
	}
	if policy == policyTerminal {
		if ev.deliveryPending == nil {
			return false, reasonTerminalDeliveryUnknown, idleFor
		}
		pending, err := ev.deliveryPending()
		if err != nil {
			return false, reasonTerminalDeliveryUnknown, idleFor
		}
		if pending {
			return false, reasonTerminalDeliveryPending, idleFor
		}
		return true, reasonTerminalSession, idleFor
	}

	if policy == policyFinishedWait {
		if ev.deliveryPending == nil {
			return false, reasonFinishedDeliveryUnknown, idleFor
		}
		pending, err := ev.deliveryPending()
		if err != nil {
			return false, reasonFinishedDeliveryUnknown, idleFor
		}
		if pending {
			return false, reasonFinishedDeliveryPending, idleFor
		}
		if ev.progressWait == nil {
			return false, reasonFinishedProgressWaitUnknown, idleFor
		}
		progress, err := ev.progressWait()
		if err != nil {
			return false, reasonFinishedProgressWaitUnknown, idleFor
		}
		if progress {
			return false, reasonFinishedProgressWait, idleFor
		}
		if ev.sessionAttention == nil {
			return false, reasonFinishedAttentionUnknown, idleFor
		}
		attention, err := ev.sessionAttention()
		if err != nil || attention == nil {
			return false, reasonFinishedAttentionUnknown, idleFor
		}
		ev.attentionKind = attention.GetKind()
		switch attention.GetKind() {
		case pb.AttentionKind_ATTENTION_KIND_REVIEW, pb.AttentionKind_ATTENTION_KIND_MERGE:
		case pb.AttentionKind_ATTENTION_KIND_FIX:
			if len(attention.GetParkCodes()) == 0 {
				return false, reasonFinishedAttentionNotWaiting, idleFor
			}
		default:
			return false, reasonFinishedAttentionNotWaiting, idleFor
		}
		if attention.GetSince() != nil && now.Sub(attention.GetSince().AsTime()) < threshold {
			return false, reasonFinishedAttentionWithinGrace, idleFor
		}
	}
	// Live-session reaping preserves the transcript a later wake needs.
	if ev.resumeSessionID == "" {
		return false, reasonIdleNoResumeSessionID, idleFor
	}
	if ev.transcriptPresent == nil {
		return false, reasonIdleTranscriptOracle, idleFor
	}
	if !ev.transcriptPresent() {
		return false, reasonIdleTranscriptMissing, idleFor
	}

	if policy == policyFinishedWait {
		return true, reasonFinishedWaitingOnHuman, idleFor
	}
	return true, reasonIdleTooLong, idleFor
}
