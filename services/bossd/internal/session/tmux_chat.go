package session

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/recurser/bossd/internal/domain"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	libskillinstall "github.com/recurser/bossalib/contract/plugin/skillinstall"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/chatlabel"
	"github.com/recurser/bossalib/kit/config"
	bossalog "github.com/recurser/bossalib/kit/log"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/adapter/dotenv"
	gitpkg "github.com/recurser/bossd/internal/adapter/git"
	"github.com/recurser/bossd/internal/adapter/tmux"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/detach"
	"github.com/recurser/bossd/internal/domain/repotrust"
	"github.com/recurser/bossd/internal/verifyjob"
	"github.com/rs/zerolog"
)

const defaultAgentCommandPrefix = "/"

// Launch-path provider-session-id discovery budgets. These are vars rather
// than consts so tests can shrink them to milliseconds instead of paying real
// wall-clock seconds; production never reassigns them.
var (
	freshProviderSessionIDResolveDeadline = 2 * time.Second
	freshProviderSessionIDResolveInterval = 100 * time.Millisecond

	// backgroundProviderSessionIDResolve* bound the retry that continues past
	// the foreground deadline. Codex opens its rollout fd some way into
	// startup, so a cold worktree routinely misses the 2s foreground window —
	// and the launch must not block on it. Rather than leave the chat
	// permanently unbound (the BOS-1144 defect), discovery continues in a
	// bounded background loop that binds the id when the fd appears. Mirrors
	// the attach path's providerSessionIDBackgroundDiscovery* budgets in
	// internal/server.
	backgroundProviderSessionIDResolveTimeout  = time.Minute
	backgroundProviderSessionIDResolveInterval = time.Second

	// providerSessionIDPersistTimeout bounds the store re-read plus write once
	// an id has been found. Deliberately NOT the discovery budget — see
	// bindProviderSessionID.
	providerSessionIDPersistTimeout = 5 * time.Second
)

var (
	ErrRepairChatNotReclaimable  = errors.New("repair chat not reclaimable")
	ErrRepairChatSessionMismatch = errors.New("repair chat belongs to a different session")
	ErrRepairChatActive          = errors.New("repair chat active or not stale")
)

// capabilityPreflightError marks a headless-capability preflight failure raised
// by the authoritative probe in startTmuxChat. Unlike the post-setup probe in
// StartSession, that one runs after the worktree and branch have already been
// persisted, so StartSession matches this type with errors.As to roll both back
// (the cron caller in taskorchestrator drops only the session row, which would
// otherwise strand them and make the next attempt collide with the branch).
// Every other startTmuxChat failure keeps its existing no-rollback behavior.
//
// Error() returns the wrapped message verbatim, so wrapping in this type does
// not change what callers log or surface.
type capabilityPreflightError struct{ err error }

func (e capabilityPreflightError) Error() string { return e.err.Error() }

func (e capabilityPreflightError) Unwrap() error { return e.err }

type ReclaimRepairChatResult struct {
	Reclaimed       bool
	TmuxSessionName string
}

// DeliveryIntent is how a ChatInput's payload is delivered to the tmux composer.
type DeliveryIntent int

const (
	// DeliveryPrefillOnly prefills the composer without submitting — the safe
	// zero value: a caller that forgets to set intent never triggers an
	// unwanted auto-run.
	DeliveryPrefillOnly DeliveryIntent = iota
	// DeliverySubmit types/pastes the payload, presses Enter, and verifies it
	// left the composer (retry once, then loud error). Set by unattended
	// provenance.
	DeliverySubmit
)

// ChatInput is the pane input for a tmux-hosted agent chat. Prompt is raw text;
// Command is a boss command name without an agent-specific prefix.
type ChatInput struct {
	Prompt  string
	Command string
	// Delivery is the explicit delivery intent for this input: whether the
	// payload is submitted-and-verified (DeliverySubmit) or merely prefilled
	// into the composer for someone else to submit (DeliveryPrefillOnly, the
	// zero value). Intent is derived from session provenance at the call site,
	// never guessed from the payload's content.
	Delivery DeliveryIntent
	// DeliveryOptional marks the payload as INFORMATIONAL: a delivery or submit
	// failure the SUBMIT VERIFIER classified is logged and the launch still
	// reports success, instead of stamping the chat "(failed to start)" and
	// failing the caller. Set it only for a payload whose loss leaves a correct,
	// usable pane behind — the account-switch notice (BOS-1135) is the first:
	// the account is already rebound and the pane is already up, so failing the
	// switch over a cosmetic line would make a completed switch read as failed.
	// The zero value (false) keeps every existing caller's loud behaviour.
	//
	// Scope: it is honoured by StartTmuxChat's launch-time injection only, and
	// it never softens an OutcomeUnclassified failure — a pane that never became
	// ready still fails loudly. It is not a general "ignore delivery errors"
	// flag, and no other injection site consults it.
	DeliveryOptional bool
	// AccountID, when non-nil, is an EXPLICIT account override for this spawn,
	// preferred over the session's AccountID seed. It exists for the respawn
	// after a chat-scoped account switch that could not resume: no resumedChat
	// is loaded on that path, so without it the fresh chat row is created — and
	// its credentials resolved — from sessions.account_id, i.e. the account the
	// operator just switched AWAY from (BOS-1135).
	//
	// Explicit only. Do NOT widen this into "infer the account from the chat we
	// just killed": that reintroduces the same implicit-authority bug one layer
	// out. A resumed chat's own binding still wins over it; it only displaces
	// the session seed. A non-nil pointer to "" is the system-default account 0,
	// exactly as elsewhere.
	AccountID *string
	// AgentName and Model, when non-nil and non-empty, are EXPLICIT provider and
	// model overrides for this spawn, preferred over the session's seed. They are
	// the exact counterparts of AccountID and exist for the same respawn: a
	// chat-scoped account switch that could not resume loads no resumedChat, so
	// without them the fresh row is created — and its runner, credentials and
	// preflight resolved — from the SESSION's agent_name/model. For a cross-agent
	// chat (a Codex chat inside a Claude session) that pairs the switched-to Codex
	// account with a Claude spawn: the Claude runner builds argv while account
	// materialization dispatches on the account's own provider, handing Codex env
	// to a Claude process (BOS-1135).
	//
	// Carrying them is what makes the fresh path agree with the resumable one,
	// which already reads provider and model off the chat row. Explicit only, and
	// bounded by the same rule as AccountID: a resumed chat's own binding still
	// wins: these only displace the session seed.
	AgentName *string
	Model     *string
	// Subagent, when non-nil, is the chat's OWN subagent binding for this spawn,
	// the pool counterpart of AccountID: a fresh row that replaces another chat
	// carries the replaced chat's own binding, since there is no row to read it
	// from. Nil inherits the session's. A non-nil zero binding is an own binding
	// that runs subagents on the main pool. A resumed chat's own row still wins
	// (spawnSubagentBinding). Take the value from
	// domain.AgentChat.SubagentForReplacement; do not infer it from the session.
	Subagent *models.SubagentBinding
	// ResumeAgentSessionID, when set, resumes this prior agent session instead
	// of minting a fresh one (claude `--resume <id>`), preserving the agent's
	// memory of earlier attempts. The id is reused as the bossd correlation key
	// (log path, finalize hook, tmux name, completion arming) so everything
	// stays keyed on a single id. When the prior chat has a provider-owned
	// session id, StartTmuxChat keeps this logical id for bossd bookkeeping and
	// passes the provider id to the agent CLI's resume flag.
	ResumeAgentSessionID string
	// Role is the purpose of the chat a fresh launch creates. A resume keeps
	// the resumed row's own role: a chat's role never changes.
	Role domain.AgentChatRole
}

func (i ChatInput) render(commandPrefix string) string {
	if i.Command == "" {
		return i.Prompt
	}
	if commandPrefix == "" {
		commandPrefix = defaultAgentCommandPrefix
	}
	return commandPrefix + strings.TrimLeft(i.Command, "/$")
}

// chatInputMechanicsFromPrompt selects the delivery MECHANICS for a stored plan:
// whether the payload is carried as a boss command (the Command field, which the
// tmux layer delivers via literal send-keys with the agent's command prefix) or
// as raw prompt text (the Prompt field, delivered via bracketed paste). It makes
// no decision about whether the payload is submitted — that delivery intent is
// set by the caller from session provenance (ChatInput.Delivery).
//
// The payload is carried as a Command when, after trimming surrounding
// whitespace, its leading token begins with "/" or "$", with or without
// arguments — e.g. "/bs-sweep-mutation" or "/wc-merge-review headless". The whole
// single line (command + args) is preserved. Multi-line payloads, and free-text
// whose leading token is not "/" or "$" (including text that merely contains an
// embedded slash/dollar such as a path, URL, or price), are carried as a Prompt.
// Detection is deliberately leading-token-only: matching an embedded "/" or "$"
// would truncate legitimate free-text into the command field and change how it is
// keyed for delivery.
func chatInputMechanicsFromPrompt(prompt string) ChatInput {
	trimmed := strings.TrimSpace(prompt)
	if strings.ContainsAny(trimmed, "\r\n") {
		return ChatInput{Prompt: prompt}
	}
	if strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "$") {
		return ChatInput{Command: trimmed}
	}
	return ChatInput{Prompt: prompt}
}

// isInstalledSkillCommand reports whether command's leading token (after its
// "/" or "$" prefix) names an installed custom skill for the target agent. The
// check is name-based instead of namespace-based so project-local commands such
// as api-review/tui-qa and shipped bs-* commands are adapted too, while native
// agent built-ins ("/model", "/status") are delivered verbatim when no matching
// skill exists on disk.
func isInstalledSkillCommand(command, commandPrefix, worktreePath string) bool {
	name := skillCommandName(command)
	if name == "" {
		return false
	}
	for _, dir := range skillSearchDirs(commandPrefix, worktreePath) {
		if skillExistsInDir(dir, name) {
			return true
		}
	}
	return false
}

func skillCommandName(command string) string {
	body := strings.TrimLeft(command, "/$")
	fields := strings.Fields(body)
	if len(fields) == 0 {
		return ""
	}
	name := fields[0]
	if strings.ContainsAny(name, `/\`) {
		return ""
	}
	return name
}

func skillSearchDirs(commandPrefix, worktreePath string) []string {
	agentDir := ".claude"
	if commandPrefix == "$" {
		agentDir = ".codex"
	}
	var dirs []string
	if worktreePath != "" {
		dirs = append(dirs, filepath.Join(worktreePath, agentDir, "skills"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, agentDir, "skills"))
	}
	return dirs
}

func skillExistsInDir(dir, name string) bool {
	if dir == "" {
		return false
	}
	if hasSkillFile(filepath.Join(dir, name)) {
		return true
	}
	matches, err := filepath.Glob(filepath.Join(dir, "*", name))
	if err != nil {
		return false
	}
	for _, match := range matches {
		if hasSkillFile(match) {
			return true
		}
	}
	return false
}

func hasSkillFile(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, "SKILL.md"))
	return err == nil && !info.IsDir()
}

// RenderBossCommandPrefix rewrites an installed custom skill command's leading
// prefix to the given agent command prefix, leaving everything else untouched:
// native agent built-ins ("/model", "/status") and free text pass through
// verbatim. It is the live-send analogue of the plan-launch rendering
// (chatInputMechanicsFromPrompt + ChatInput.render), scoped to the custom skill
// names installed for the target agent so a caller hands an agent-neutral
// "/boss-repair watch" or "/api-review" to a codex chat (prefix "$") and the
// chat receives "$boss-repair watch" or "$api-review", while a codex user's
// "/status" reaches codex unchanged. An empty prefix defaults to claude's "/".
//
// Only the first line is read as a command. A multi-line message that opens
// with a skill command ("/boss-repair 12\n\n<operator note>") has that command
// rewritten and every later line kept
// byte for byte; left alone, codex rejects the whole message as an
// unrecognized command.
func RenderBossCommandPrefix(message, commandPrefix, worktreePath string) string {
	firstLine, rest, multiLine := strings.Cut(strings.TrimLeftFunc(message, unicode.IsSpace), "\n")
	input := chatInputMechanicsFromPrompt(firstLine)
	if input.Command == "" || !isInstalledSkillCommand(input.Command, commandPrefix, worktreePath) {
		return message
	}
	if !multiLine {
		return input.render(commandPrefix)
	}
	return input.render(commandPrefix) + "\n" + rest
}

// StartTmuxChat boots a Claude (or other agent) run inside a detached tmux
// session and registers it as an agent_chats row so the chat list view can
// surface it. It is the generalized form of the cron-only helper that
// formerly lived under startTmuxChat: any caller that needs a tmux-
// hosted chat (cron fire, repair sweep, future interactive UI button)
// should funnel through here so the lifecycle and DB invariants stay in
// one place.
//
// Callers must serialize concurrent invocations for the same sessionID;
// this method is not safe to call from multiple goroutines on the same
// session. The host RPC layer (Task 2's HostServiceServer.StartChatRun)
// and the cron wrapper both satisfy this by holding a per-session lock
// or being single-flight per session.
//
// Steps, all of which must succeed for the call to return cleanly:
//
//  1. Verify tmux is wired up and available on the host AND that the
//     agent runner client for sess.AgentName is loaded. Either failure
//     yields a typed FailedPrecondition error so the caller (e.g. a host
//     RPC) can surface it as gRPC FailedPrecondition without rewrapping.
//  2. Idempotency: if an agent_chats row already exists for this session
//     whose tmux_session_name is alive in tmux, return AlreadyExists with
//     the existing agent_session_id returned in the success-shaped string
//     slot alongside the typed error (caller checks
//     status.Code(err) == codes.AlreadyExists and reads the returned
//     string). Stale rows (tmux exited under us) have their
//     tmux_session_name cleared — the row itself is preserved as a
//     historical chat-list entry — and the call proceeds with a fresh
//     launch.
//  3. Mint a fresh agent_session_id (UUID) and resolve the per-chat tmux
//     session name via tmux.ChatSessionName.
//  4. Resolve argv via the agent plugin's BuildInteractiveCommand. Empty
//     argv is a hard error before any tmux process is spawned.
//  5. Spawn a detached tmux session running that argv in the worktree.
//  6. Persist an agent_chats row using the supplied title.
//  7. Stamp the resolved tmux session name on the row so the chat list
//     surfaces a live "attach" target.
//  8. When hookOpts.Token is non-empty, call ConfigureFinalizeHook with
//     the agent_session_id, the supplied token, and l.hookPort so the
//     claude plugin writes a run-keyed Stop-hook entry in
//     settings.local.json. The hook server then routes Stop POSTs for
//     this run to /hooks/agent-run-complete/<agent_session_id>, which
//     unblocks the matching WaitChatRun call. Skipped when Token is "".
//  9. Inject the supplied input into the tmux session unless the plugin
//     embedded it in argv. When it did and the runner declares
//     can_confirm_delivery, wait for the delivery receipt instead
//     (confirmLaunchDelivery): a start whose input is not confirmed has its
//     pane killed and is stamped failed.
//
// Failures after step 5 (tmux is live) tear tmux down and delete the
// agent_chats row before returning, so a retried sweep doesn't leak.
//
// HookOpts carries the optional run-scoped Stop-hook configuration that
// callers (eg. Task 4's HostServiceServer.StartChatRun) plumb through so
// that the daemon receives a Stop-hook callback for the just-spawned
// agent run. The cron path leaves this zero-valued — the cron hook is
// session-keyed and is wired earlier in StartSession.
//
// Token is the per-run bearer secret stamped into a SIBLING entry in
// settings.local.json (alongside any session-keyed cron entry); when
// Token is empty StartTmuxChat does not call ConfigureFinalizeHook at
// all. The hook port itself is read from l.hookPort so callers don't
// have to know about it.
type HookOpts struct {
	// Token is the per-run bearer token written into settings.local.json
	// for the run-scoped Stop hook. Empty disables run-keyed hook config.
	Token string

	// AllowSiblingChat bypasses the per-session live-chat idempotency check
	// for callers that intentionally launch an additional chat next to an
	// existing primary chat, such as cron finalization.
	AllowSiblingChat bool

	// HeadlessCapabilityProfile is the profile StartSession deferred until this
	// worktree's effective tmux environment was available. Direct chat callers
	// leave it unspecified and retain their existing launch path.
	HeadlessCapabilityProfile bossanovav1.HeadlessCapabilityProfile

	// AgentSessionID, when set, is the id a FRESH launch uses instead of
	// minting one. StartChatRun mints it so it can register the run's hook
	// token before the agent can possibly post a completion. Ignored on a
	// resume, which reuses the resumed chat's own id.
	AgentSessionID string

	// AutonomousRun marks a launch that runs with no human watching, so the
	// capability profile must be selected here — from the agent that will
	// actually spawn — rather than by a caller that can only see the session's
	// persisted agent name. Ignored when HeadlessCapabilityProfile is set
	// explicitly.
	AutonomousRun bool
}

// Note: this method calls ConfigureFinalizeHook only when hookOpts.Token
// is non-empty. The cron path configures the hook earlier in StartSession
// (keyed by session_id); the repair path passes a run-keyed token here so
// the claude plugin can write a sibling Stop-hook entry.
func (l *Lifecycle) StartTmuxChat(ctx context.Context, sessionID string, input ChatInput, title string, hookOpts HookOpts) (_ string, retErr error) {
	// Step 1a: tmux must be available; otherwise there's nowhere to host the run.
	if l.tmux == nil || !l.tmux.Available(ctx) {
		return "", grpcstatus.Errorf(codes.FailedPrecondition,
			"tmux unavailable: cannot host tmux chat for session %s", sessionID)
	}

	if l.agentChats == nil {
		// A nil AgentChatStore would leave the tmux session orphaned with
		// no matching DB row, which the boss UI cannot recover. Reject
		// early so callers don't leak a tmux session.
		return "", grpcstatus.Errorf(codes.FailedPrecondition,
			"agentChats store unavailable: cannot host tmux chat for session %s", sessionID)
	}

	if l.agentLogsDir == "" {
		return "", grpcstatus.Errorf(codes.FailedPrecondition,
			"agent logs dir not configured: SetAgentLogsDir must be called before StartTmuxChat")
	}

	sess, err := l.sessions.Get(ctx, sessionID)
	if err != nil {
		return "", fmt.Errorf("get session %s: %w", sessionID, err)
	}
	if sess.WorktreePath == "" {
		return "", grpcstatus.Errorf(codes.FailedPrecondition,
			"session %s has no worktree path", sessionID)
	}

	// Step 1b: agent runner client for sess.AgentName must be loaded.
	client, err := l.agentClientFor(sess)
	if err != nil {
		return "", grpcstatus.Errorf(codes.FailedPrecondition,
			"agent runner not loaded for session %s: %v", sessionID, err)
	}

	// Step 2: resolve the requested resume target before idempotency. A
	// completed repair pass can leave its tmux pane alive at the prompt; the
	// next repair iteration should send the resumed command into that same
	// pane instead of tripping the generic duplicate-chat guard.
	resuming := input.ResumeAgentSessionID != ""
	// resumeTargetID is the id the CALLER named. It may be bossd's durable
	// agent_session_id or a provider session id, so it is kept verbatim for the
	// live-pane match and for the provider-facing BuildInteractiveCommand on
	// that path, while agentSessionID below is re-bound to the row's own
	// durable id once a row is found.
	resumeTargetID := input.ResumeAgentSessionID
	agentSessionID := input.ResumeAgentSessionID
	providerSessionID := agentSessionID
	var resumedChat *domain.AgentChat
	if resuming {
		// agentSessionID is bossd's durable correlation key. Providers such as
		// OpenCode mint a different session id, which is the only value their
		// resume flag accepts. Keep the former for rows/logs/hooks, but send the
		// latter to BuildInteractiveCommand when it is already known.
		existing, getErr := l.agentChats.GetByAgentSessionID(ctx, resumeTargetID)
		switch {
		case getErr == nil && existing != nil:
			resumedChat = existing
		case getErr != nil && !errors.Is(getErr, domain.ErrNotFound):
			return "", fmt.Errorf("get prior agent chat %s: %w", resumeTargetID, getErr)
		default:
			// No row keys on this id as an agent_session_id. It may still be a
			// PROVIDER session id: the repair plugin resumes a codex iteration by
			// exactly that (repairResumeSessionID). Resolve it here so a resume
			// whose pane has already exited is not refused — the live-pane branch
			// below accepts a provider id too, but only while a pane survives.
			match, matchErr := l.chatByProviderSessionID(ctx, sessionID, resumeTargetID)
			if matchErr != nil {
				return "", matchErr
			}
			resumedChat = match
		}
		if resumedChat != nil {
			// Stay keyed on the row's OWN agent_session_id so rows, logs, hooks
			// and tmux names all address bossd's durable id even when the caller
			// resumed by a provider id.
			agentSessionID = resumedChat.AgentSessionID
			providerSessionID = agentSessionID
			if resumedChat.ProviderSessionID != nil && *resumedChat.ProviderSessionID != "" {
				providerSessionID = *resumedChat.ProviderSessionID
			}
		}
	}

	// Step 3: idempotency check — if a previous launch's tmux is still
	// alive, treat this as a no-op and bubble the existing agent_session_id
	// up. Stale rows (tmux already exited) are cleaned out so the caller
	// can retry from a clean slate. Some callers intentionally launch a
	// sibling chat next to an existing primary chat; they opt out via
	// HookOpts.AllowSiblingChat.
	if !hookOpts.AllowSiblingChat {
		if existing, found, idemErr := l.findLiveTmuxChat(ctx, sessionID, resumeTargetID); idemErr != nil {
			return "", idemErr
		} else if found {
			if resuming && liveChatMatchesResumeTarget(existing, resumeTargetID) {
				return l.sendInputToLiveTmuxChat(ctx, sess, client, input, existing, resumeTargetID, hookOpts)
			}
			// Return the existing agent_session_id in the success-shaped string
			// slot alongside the typed AlreadyExists error so callers can read
			// it without parsing the human-readable message.
			return existing.AgentSessionID, grpcstatus.Errorf(codes.AlreadyExists,
				"tmux chat already active for session %s", sessionID)
		}
	}

	// Step 3b: a resume that reaches here must have a row to resume into.
	// Reconstructing one from the parent session's defaults is what turned an
	// interrupted codex chat into a fresh claude chat (BOS-1143), and re-keying
	// a provider id onto a new row is the duplicate-live-chat hazard
	// switchResumeID documents. Refuse instead — and refuse HERE, ahead of the
	// tmux launch, so the refusal costs no pane and no agent process. Step 2
	// already resolved the row under EITHER key — bossd's agent_session_id, then
	// this session's provider_session_id — and a live pane returned above, so
	// what lands here is a resume naming an id no row of this session carries.
	if resuming && resumedChat == nil {
		return "", &ResumedChatMissingError{AgentSessionID: resumeTargetID}
	}

	// Step 4: resolve the agent session id. A resume request reuses the prior
	// id so logs/hooks/tmux/completion all stay keyed on one id; otherwise mint
	// a fresh one.
	if !resuming {
		agentSessionID = hookOpts.AgentSessionID
		if agentSessionID == "" {
			agentSessionID = l.newTmuxChatAgentSessionID()
		}
		providerSessionID = agentSessionID
	}
	tmuxName := tmux.ChatSessionName(sess.RepoID, agentSessionID)
	logPath := l.agentLogPathFor(agentSessionID)

	// BOS-381: provider/account/model authority lives on the chat. For a fresh
	// launch this is the first chat, so the session's resolved seed governs. For
	// a resume/respawn (e.g. a cross-agent switch_account respawn) the existing
	// chat row already carries its own provider/account/model — read them so the
	// respawn dispatches under the chat's runner, credentials, and model rather
	// than the session's stale seed. A chat that never bound its own account
	// (nil) or model ("") inherits the session's mirrored value.
	spawnAgentName, spawnModel, spawnAccountID := sess.AgentName, sess.Model, sess.AccountID
	// chatBoundAccount records WHICH layer supplied spawnAccountID, because that
	// — not the value — decides whether the failover-proxy target below is
	// chat-scoped or session-scoped (BOS-1135). Deriving it from the value would
	// be wrong in the common case where a chat's account happens to equal the
	// session's.
	chatBoundAccount := false
	// modelBound records whether a layer ABOVE the session seed supplied
	// spawnModel, because only a seeded model may be reset across agents
	// below. Deriving it from the value would be wrong when a chat's model
	// happens to equal the session's.
	modelBound := false
	if resumedChat != nil {
		if resumedChat.AgentName != "" {
			spawnAgentName = resumedChat.AgentName
		}
		if resumedChat.Model != "" {
			spawnModel = resumedChat.Model
			modelBound = true
		}
		if resumedChat.AccountID != nil {
			spawnAccountID = resumedChat.AccountID
			chatBoundAccount = true
		}
	}
	// An explicit caller override displaces the SESSION seed but never a resumed
	// chat's own binding — the row is the durable authority whenever it carries
	// one. Its only production setter is the account switch's non-resumable
	// respawn, which has no row to read.
	if !chatBoundAccount && input.AccountID != nil {
		spawnAccountID = input.AccountID
		chatBoundAccount = true
	}
	// Provider and model follow the SAME rule, mirroring the resumedChat guards
	// above: a row that carried its own value has already won, so an explicit
	// override displaces only the session seed. Without them the non-resumable
	// switch respawn would come back up under the parent session's provider while
	// persisting the switched-to account, pairing one provider's credentials with
	// another's runner (BOS-1135).
	//
	// Both must land BEFORE spawnEffort and the runner re-selection below, which
	// read spawnAgentName to pick the effort scale and the runner plugin.
	if resumedChat == nil || resumedChat.AgentName == "" {
		if input.AgentName != nil && *input.AgentName != "" {
			spawnAgentName = *input.AgentName
		}
	}
	if resumedChat == nil || resumedChat.Model == "" {
		if input.Model != nil && *input.Model != "" {
			spawnModel = *input.Model
			modelBound = true
		}
	}
	// A cross-agent spawn must never inherit the SESSION's model: model ids are
	// provider-scoped, so a codex chat under a claude session would come back up
	// as `codex --model <claude model id>` and fail after the account switch had
	// already killed its old pane. A model the chat row or an explicit override
	// supplied has already won above. Resolved before the account, so account
	// selection sees the model that will run (BOS-1135).
	if !modelBound {
		spawnModel = ChatModel("", spawnAgentName, launchRole(resumedChat, input.Role), sess.AgentName, sess.Model)
	}
	// A binding to a disabled or suspended account is stale. Launch on the
	// provider's default instead, and when the binding came from the session
	// seed, move the seed too so the session's next chat starts there as well.
	inService, replaced, err := l.InServiceAgentAccount(ctx, spawnAgentName, spawnModel, spawnAccountID)
	if err != nil {
		return "", grpcstatus.Error(codes.FailedPrecondition, err.Error())
	}
	if replaced {
		spawnAccountID = inService
		if !chatBoundAccount && spawnAgentName == sess.AgentName {
			if err := l.MoveSessionAgentAccount(ctx, sess, *inService); err != nil {
				return "", err
			}
		}
	}
	spawnEffort := chatEffort(resumedChat, EffectiveEffortForAgent(sess.AgentName, sess.EffectiveEffort, spawnAgentName))
	// Re-select the runner plugin when the chat's provider differs from the
	// session's — a cross-agent chat spawns its own runner.
	if spawnAgentName != sess.AgentName {
		if c, cerr := l.clientForAgentName(spawnAgentName); cerr == nil && c != nil {
			client = c
		} else if cerr != nil {
			return "", grpcstatus.Errorf(codes.FailedPrecondition,
				"agent runner not loaded for chat %s: %v", agentSessionID, cerr)
		}
	}
	// Build a session view carrying the chat's provider/account for the env
	// overlay resolvers (account materialization + failover proxy are keyed off
	// AgentName/AccountID). Shares all other fields by value.
	spawnSess := sess
	if spawnAgentName != sess.AgentName || spawnAccountID != sess.AccountID {
		cp := *sess
		cp.AgentName = spawnAgentName
		cp.AccountID = spawnAccountID
		spawnSess = &cp
	}

	repo := RepoForSessionEnv(ctx, l.repos, sess.RepoID, sess.ID, "start tmux chat", l.logger)
	// An autonomous caller declares only its intent; the profile is selected
	// here because this is the first point that knows which agent will actually
	// spawn. A caller keying on the session's persisted agent name gets a
	// cross-agent chat wrong in both directions: it skips the gate for a codex
	// chat inside a claude session, and hands claude a profile it answers
	// Unimplemented for inside a codex session. An explicitly-supplied profile
	// still wins, mirroring StartSession.
	//
	// The name is resolved here but the preflight below is handed the raw
	// spawnAgentName, which agrees only because the dispatcher resolves it
	// again on the way in. Resolve here anyway: the policy must see the name
	// the launch will really use, not depend on someone else re-deriving it.
	if hookOpts.HeadlessCapabilityProfile == bossanovav1.HeadlessCapabilityProfile_HEADLESS_CAPABILITY_PROFILE_UNSPECIFIED && hookOpts.AutonomousRun {
		hookOpts.HeadlessCapabilityProfile = headlessCapabilityProfileForAutonomousRun(l.resolveAgentName(spawnAgentName), l.trackerAdapterForSession(sess, repo))
	}

	// Resolve the launch environment before building argv. Plugins that prepare
	// an isolated config home must use the same home selection as the tmux child.
	// The account authority decides the failover-proxy target: a chat-bound
	// account gets a CHAT-scoped token (resolved through agent_chats.account_id),
	// a session-seeded one keeps the session-scoped token it always had. The chat
	// view is synthesized rather than read back because on a fresh respawn the
	// agent_chats row does not exist until Step 7. TokenForChat carries the
	// account id as its target's fallback, but that fallback is only reached
	// once the row EXISTS and carries no account of its own: chatProxyBinding
	// returns no binding at all while GetByAgentSessionID reports not-found,
	// before the fallback is ever read. The Step 6 -> Step 7 gap is therefore
	// NOT covered by it.
	spawnSubagent := spawnSubagentBinding(resumedChat, input.Subagent)
	spawnChat := synthesizeSpawnChat(sessionID, agentSessionID, spawnAgentName, spawnAccountID, chatBoundAccount, spawnSubagent)
	// BOS-1142: resolved before argv and before any pane exists, so a bound
	// account whose credentials cannot be injected refuses the chat rather than
	// starting it on the agent CLI's ambient login.
	chatAccountEnv, accountErr := l.resolveAccountEnvForChat(ctx, spawnSess, spawnChat)
	if accountErr != nil {
		// Wrapped, not flattened: redactedInjection keeps the message masked for
		// the start RPC while leaving Unwrap intact so the typed injection
		// outcome survives this seam.
		return "", fmt.Errorf("resolve account env for session %s: %w", sessionID, redactedInjection(accountErr))
	}
	launchFacts := resolveChatLaunchFacts(sess, agentSessionID, spawnAgentName, hookOpts.AutonomousRun, repo)
	tmuxEnv := resolveWorktreeRelativeHomes(dotenv.OverlayWithRepo(mergeSessionEnv(meteredSessionEnv(launchFacts, l.ghUsageShim), chatAccountEnv, l.resolveProofEnvFor(repo)), sess.WorktreePath, repo), sess.WorktreePath)

	// Step 5: resolve argv via the plugin. The plugin owns flags like
	// --dangerously-skip-permissions and the tee-to-log redirect.
	// Only a submitted input is offered as a startup input (prepareLaunchInput);
	// a prefill keeps the pane path below.
	launch := l.prepareLaunchInput(input, agentSessionID, sessionID)
	if launch.path != "" {
		defer func() {
			if retErr != nil {
				l.removeInitialInputFile(launch.path, sessionID)
			}
		}()
	}
	appendPrompt, promptClasses := buildAppendSystemPromptFromFacts(launchFacts, ResolveSubagentGrantForSpawn(l.logger))
	subagentModel := domain.TakeSubagentModel(tmuxEnv)
	cmdResp, err := client.BuildInteractiveCommand(ctx, &bossanovav1.BuildInteractiveCommandRequest{
		SubagentModel:        subagentModel,
		SessionId:            providerSessionID,
		Resume:               resuming,
		LogPath:              logPath,
		InitialPrompt:        launch.prompt,
		InitialCommand:       launch.command,
		InitialInputPath:     launch.path,
		WorktreePath:         sess.WorktreePath,
		AppendSystemPrompt:   appendPrompt,
		Model:                spawnModel,
		Effort:               spawnEffort,
		ConfigHomeEnv:        configHomeEnv(tmuxEnv),
		IsClaudeProxyEnabled: tmuxEnv["ANTHROPIC_API_KEY"] == domain.SentinelAPIKey,
		HookPort:             clampInt32(l.hookPort),
		// Only a locally trusted repo may have its own agent configuration
		// pre-trusted (Codex project trust, BOS-1562); a failed lookup is
		// untrusted, and an untrusted launch revokes any earlier pre-trust —
		// except in the repo's own checkout, where it denies: that launch runs
		// untrusted and nothing is persisted.
		ProjectTrust:               repotrust.ProjectTrustFor(repo, sess.WorktreePath),
		HookReceiptToken:           l.PromptReceiptToken(providerSessionID),
		UnattendedPermissionPolicy: unattendedPermissionPolicyIf(launchFacts.IsUnattended, sess.WorktreePath, repo),
	})
	if err != nil {
		return "", fmt.Errorf("build interactive command for session %s: %w", sessionID, err)
	}
	if cmdResp == nil || len(cmdResp.Argv) == 0 {
		return "", grpcstatus.Errorf(codes.FailedPrecondition,
			"agent runner for session %s returned empty argv", sessionID)
	}
	defer RemoveClaudePolicySettingsFromArgvOnError(&retErr, cmdResp.Argv, l.logger)
	// A runner can only consume an input it was offered. Honouring the flag
	// without one would silently drop a prefill this launch never handed over.
	consumesInitialInput := cmdResp.GetConsumesInitialInput() && launch.offered()
	// Argv delivery types nothing into the pane, so the pane cannot confirm the
	// input ran; a runner that can confirm it some other way says so, and the
	// launch then waits for that receipt (Step 9b).
	confirmDelivery := consumesInitialInput && cmdResp.GetCanConfirmDelivery()
	if err := l.settleLaunchInputFile(launch, cmdResp.Argv, sessionID); err != nil {
		return "", grpcstatus.Errorf(codes.FailedPrecondition,
			"agent runner for session %s: %v", sessionID, err)
	}
	// Report — never enforce. argv is spawned exactly as the runner returned it;
	// the declaration only decides whether bossd says out loud that instructions
	// it built never reached the command line.
	LogUndeliveredInstructions(l.logger, sess.ID, agentSessionID, spawnAgentName,
		promptClasses, cmdResp.GetAppendSystemPromptSupport())

	// Validate and launch against the resolved map. A
	// tmux-hosted launch can receive CODEX_HOME or HOME from its worktree .env,
	// so this is the only environment the tmux child actually inherits.
	//
	// StartSession has already run the same check before creating the worktree,
	// against the repo checkout's .env — the file this worktree's .env is copied
	// from — so a bad profile is normally rejected without stranding artifacts.
	// This re-check is authoritative for the case those two can diverge (a repo
	// whose setup script is skipped or does not copy .env), and it still runs
	// before hook configuration and tmux creation. Unlike the first probe it
	// runs after the worktree and branch have been persisted, so both failures
	// below are wrapped in capabilityPreflightError — StartSession matches that
	// type and applies the same rollback rather than stranding them.
	if hookOpts.HeadlessCapabilityProfile != bossanovav1.HeadlessCapabilityProfile_HEADLESS_CAPABILITY_PROFILE_UNSPECIFIED {
		dispatcher, ok := l.agentRunner.(agent.HeadlessCapabilityProfilePreflightDispatcher)
		if !ok {
			return "", capabilityPreflightError{fmt.Errorf("headless capability profile %s for agent %q requires profile-aware agent dispatcher", hookOpts.HeadlessCapabilityProfile, spawnAgentName)}
		}
		// Same trust decision the BuildInteractiveCommand above carried. That
		// call already applied it to the worktree's agent config (the runner
		// writes project trust while building argv), so this probe sees the
		// launch's trust; passing it again keeps the probe right on its own.
		if err := dispatcher.PreflightByAgentWithHeadlessCapabilityProfile(ctx, spawnAgentName, sess.WorktreePath, spawnModel, spawnEffort, tmuxEnv, hookOpts.HeadlessCapabilityProfile, repotrust.ProjectTrustFor(repo, sess.WorktreePath)); err != nil {
			return "", capabilityPreflightError{fmt.Errorf("preflight headless capabilities for agent %q with profile %s: %w", spawnAgentName, hookOpts.HeadlessCapabilityProfile, err)}
		}
	}

	finalizeHookSupported := true
	if consumesInitialInput {
		hookSupported, err := l.configureFinalizeHookForTmuxChat(ctx, client, sess.WorktreePath, sessionID, agentSessionID, hookOpts)
		if err != nil {
			return "", err
		}
		finalizeHookSupported = hookSupported
	}

	// Step 6: spawn the tmux session. Cron-spawned sessions get BOSS_CRON=true
	// (and job id/name) in the session environment so the agent — and any skill
	// it runs — can detect that it is an unattended, autonomous run.
	// The session environment merges three layers with precedence managed
	// (BOSS_*) > account > proof: the allowlisted proof env (proof
	// credentials + non-secret proof constants) so the agentic proof
	// pipeline can run in this chat — including unattended cron worktrees,
	// which reach here and nowhere else — and, beneath managed but above
	// proof, an account env overlay for account rotation (empty/no-op in
	// this ticket; BOS-170 wires real per-session account binding). Managed
	// BOSS_* keys always win on conflict; secrets are never placed on
	// SessionFacts (which feeds the system prompt) and never logged. The
	// worktree's repo-local .env is overlaid beneath everything
	// (dotenv.Overlay: absent .env is a no-op) so ${VAR} expansions in the
	// worktree's .mcp.json resolve like they would in a developer's direnv
	// shell, and the repo's stored LINEAR_API_KEY / SENTRY_* secrets are filled
	// beneath the .env (dotenv.OverlayWithRepo) so a session authenticates to
	// its own repo's Linear workspace instead of the daemon's ambient one.
	//
	// A repo lookup failure is non-fatal: OverlayWithRepo(nil) still guarantees
	// LINEAR_API_KEY is present so the daemon's ambient value can never leak.
	//
	// launchedAt is stamped immediately before the spawn because it is the
	// floor of the provider-session-id time-window scan: a rollout written
	// before this instant cannot belong to this chat. Stamping it after the
	// spawn returns would exclude a fast provider's own rollout.
	//
	// A delivery receipt is expected BEFORE the spawn: the receipt hook can
	// fire the moment the agent boots, and one that arrives while nobody is
	// waiting is dropped.
	if confirmDelivery {
		release := l.deliveryReceipts.expect(providerSessionID)
		defer release()
	}
	launchedAt := time.Now().UTC()
	if err := l.tmux.NewSession(ctx, tmux.NewSessionOpts{
		Name:    tmuxName,
		WorkDir: sess.WorktreePath,
		Command: cmdResp.Argv,
		Env:     tmuxEnv,
	}); err != nil {
		// tmux's error carries its own stderr (e.g. a missing-terminfo
		// "missing or unsuitable terminal" failure). The normal agent_chats row
		// (Step 7) does not exist yet, so create-and-stamp a "(failed to start)"
		// row here best-effort — that surfaces the real reason to boss show, the
		// TUI badge, and external clients instead of only logging it.
		l.recordFailedStartChat(ctx, sessionID, agentSessionID, spawnAgentName, title, input.Role,
			fmt.Sprintf("tmux launch failed: %v", err))
		return "", fmt.Errorf("create tmux session %q: %w", tmuxName, err)
	}

	// Step 6a: arm pipe-pane so pane output is mirrored to logPath. This
	// replaces the previous in-process `claude … | tee log` wrapping the
	// claude plugin used to apply in BuildInteractiveCommand: piping the
	// agent's stdout through tee made isatty(stdout)=false, and modern
	// claude treats a non-TTY stdout as headless-print mode (it bails
	// with "Input must be provided either through stdin or as a prompt
	// argument when using --print"). pipe-pane attaches the mirror
	// outside the process so claude keeps a real PTY on stdout.
	//
	// Best-effort: a pipe-pane failure must not abort the chat launch.
	// The pane is alive, claude is running, the user can attach and
	// drive it interactively; losing on-disk capture is a degraded but
	// usable state.
	if err := l.tmux.PipePane(ctx, tmuxName, logPath); err != nil {
		l.logger.Warn().Err(err).
			Str("session", sessionID).
			Str("agentSessionID", agentSessionID).
			Str("tmuxSession", tmuxName).
			Str("logPath", logPath).
			Msg("pipe-pane failed; chat continues without on-disk capture")
	}

	l.logger.Info().
		Str("session", sessionID).
		Str("agentSessionID", agentSessionID).
		Str("tmuxSession", tmuxName).
		Str("worktree", sess.WorktreePath).
		Msg("started agent inside tmux")

	defer func() {
		if retErr != nil {
			retErr = &failedAgentStart{err: retErr, agentSessionID: agentSessionID, tmuxName: tmuxName}
		}
	}()

	// Step 7: persist the agent_chats row. Failure here orphans the tmux
	// session so we tear it back down before returning.
	//
	// On resume the prior row still exists (findLiveTmuxChat preserves it, only
	// clearing its tmux pointer), so it is updated in place. It must NOT be
	// deleted and re-created: the re-create dropped provider_session_id and
	// re-derived agent_name/model/account_id from the parent session, which is
	// how an interrupted codex chat came back as a claude one (BOS-1143). The
	// spawn* values written here are already the row's own values whenever it
	// carries them, so this is a no-op for a bound chat and a session fill-in
	// for a legacy row that never bound its own — matching what Create did.
	if resuming {
		rebind := db.UpdateResumedChatParams{
			SessionID: &sessionID,
			Title:     &title,
			AccountID: &spawnAccountID,
			// The delete+create cleared start_error implicitly; a successful
			// relaunch must still drop the "(failed to start)" badge.
			ClearStartError: true,
		}
		if spawnAgentName != "" {
			rebind.AgentName = &spawnAgentName
		}
		if spawnModel != "" {
			rebind.Model = &spawnModel
		}
		if err := l.rebindResumedChat(ctx, agentSessionID, rebind); err != nil {
			l.killTmuxChatBestEffort(ctx, sessionID, agentSessionID, tmuxName)
			return "", fmt.Errorf("rebind agent_chats row for resume of session %s: %w", sessionID, err)
		}
	} else if _, err := l.agentChats.Create(ctx, db.CreateAgentChatParams{
		SessionID:      sessionID,
		AgentSessionID: agentSessionID,
		AgentName:      spawnAgentName,
		Title:          title,
		AccountID:      spawnAccountID,
		Subagent:       spawnSubagent,
		Model:          spawnModel,
		Role:           input.Role,
	}); err != nil {
		l.killTmuxChatBestEffort(ctx, sessionID, agentSessionID, tmuxName)
		return "", fmt.Errorf("create agent_chats row for session %s: %w", sessionID, err)
	} else {
		l.NotifyChatCreated(sessionID)
	}

	// Step 8: stamp the tmux session name onto the row.
	if err := l.agentChats.UpdateTmuxSessionName(ctx, agentSessionID, &tmuxName); err != nil {
		l.failStartBestEffort(ctx, sessionID, agentSessionID, tmuxName,
			"persist tmux session name failed: "+err.Error())
		return "", fmt.Errorf("persist tmux session name for session %s: %w", sessionID, err)
	}

	// Step 9: install a run-scoped Stop-hook entry when the caller asked
	// for one. If argv already embeds startup input, this was done before
	// tmux launch so a fast-finishing agent cannot beat hook configuration.
	if !consumesInitialInput {
		hookSupported, err := l.configureFinalizeHookForTmuxChat(ctx, client, sess.WorktreePath, sessionID, agentSessionID, hookOpts)
		if err != nil {
			l.failStartBestEffort(ctx, sessionID, agentSessionID, tmuxName,
				"configure finalize hook failed: "+err.Error())
			return "", err
		}
		finalizeHookSupported = hookSupported
	}

	if !finalizeHookSupported {
		l.armTmuxCompletionForHooklessRun(sessionID, agentSessionID, sess.RepoID)
	}

	if consumesInitialInput {
		// Step 9b: confirm the argv-delivered input actually ran.
		if confirmDelivery {
			res, err := l.confirmLaunchDelivery(ctx, input, launch, deliveryWait{
				account:                launchAccountLabel(spawnAccountID),
				transcriptConfirmation: cmdResp.GetCanConfirmDeliveryViaTranscript(),
				client:                 client,
				sessionID:              sessionID,
				agentSessionID:         agentSessionID,
				tmuxName:               tmuxName,
				worktreePath:           sess.WorktreePath,
				launchedAt:             launchedAt,
				receiptKey:             providerSessionID,
				knownProviderSessionID: knownProviderSessionID(resumedChat),
			}, logPath)
			if err != nil {
				return "", err
			}
			if res.resolved {
				return agentSessionID, nil
			}
		}
		l.persistFreshProviderSessionID(ctx, client, sess.WorktreePath, agentSessionID, tmuxName, launchedAt, resuming)
		return agentSessionID, nil
	}

	// Step 10: inject the prompt. This is the step
	// that broke for every repair attempt before #350: the broken
	// `bash -c "claude … | tee log"` argv caused the pane to show a
	// "--print needs stdin or prompt" error from claude and the ready
	// marker (❯) never appeared, so SendPlan timed out at 5s. We now
	// preserve the chat row with a start_error rather than deleting it,
	// so the operator can see exactly what was attempted even when the
	// agent never came up.
	if err := l.injectTmuxChatInput(ctx, tmuxName, logPath, true, input, cmdResp, client, spawnAgentName, providerSessionID, sessionID, agentSessionID); err != nil {
		pane, err := l.classifyStartFailure(ctx, spawnAgentName, sess.WorktreePath, tmuxName, err)
		// An INFORMATIONAL payload never fails a launch that otherwise
		// succeeded: the pane is up and correctly wired, and stamping
		// "(failed to start)" on it would mislabel a healthy chat — worse,
		// failStartBestEffort KILLS the pane, so failing here would destroy a
		// working chat over an undelivered cosmetic line. Degrade to "pane up,
		// no notice" and say so loudly in the log (BOS-1135).
		//
		// Gated on the delivery being CLASSIFIED, which is the line between the
		// two failures this branch must not confuse. Every classified outcome was
		// reached against a pane that came UP and rendered something a classifier
		// could read: not-submitted and unconfirmed are submit-verifier
		// verdicts on a live composer, and blocked-by-modal is the readiness
		// gate's refusal on a pane showing a menu instead (tmux_modal.go). Either
		// way the launch worked and only the payload did not land.
		// OutcomeUnclassified is every error neither of those produced — a
		// ready-marker timeout, a delivery command that failed to run, an empty
		// session name (tmux_submit_verify.go:55-59). There nothing ever came up,
		// the respawn genuinely failed, and the loud path below must still stamp
		// the row and reap the never-ready pane. Note the boundary is
		// classification, NOT liveness: a context cancelled DURING verification is
		// OutcomeUnconfirmed, i.e. classified and swallowed, because the pane was
		// already up when it happened.
		//
		// Degrading falls THROUGH to the single success tail below rather than
		// returning here, so any step later added to that tail cannot be
		// silently skipped on this path.
		reason := "send plan failed: " + err.Error()
		if input.Command != "" {
			reason = "send command failed: " + err.Error()
		}
		if !input.DeliveryOptional || tmux.OutcomeOf(err) == tmux.OutcomeUnclassified {
			l.failStartBestEffort(ctx, sessionID, agentSessionID, tmuxName, reason, pane)
			return "", err
		}
		// A classified outcome proves the pane was up when it was CLASSIFIED, not
		// that it still is. TWO verdicts can be minted from evidence that is a tmux
		// call which FAILED rather than a pane that was read: every
		// OutcomeUnconfirmed, and the OutcomeNotSubmitted sites where the snapshot,
		// the C-u, the post-clear capture, the re-read, the re-delivery or the
		// Enter itself errored (tmux_submit_verify.go:233, :266, :274, :298, :313,
		// :359). That second half is easy to miss because the retry is entered only
		// after a CONFIRMED-PENDING verdict, so a pane that dies during the
		// clear/redeliver/Enter dance is classified not-submitted — deliberately,
		// since C-u cannot submit — rather than unconfirmed.
		//
		// A pane whose process exited after NewSession produces exactly those
		// failures, and this spawn path does not arm RemainOnExit, so such an exit
		// collapses the session outright rather than leaving a readable zombie.
		// Classification therefore cannot tell "up but unreadable" from "gone" for
		// EITHER verdict, which is why both are gated here: ask tmux itself, or the
		// switch returns success while the row keeps a tmux_session_name pointing
		// at nothing.
		//
		// This runs BEFORE the clear below on purpose. On a definite miss the
		// branch returns, so no C-u is sent at a session that no longer exists —
		// that would be a guaranteed-failing tmux call plus a warning claiming the
		// notice may still be pending in a composer that is gone — and
		// failStartBestEffort reaps the pane regardless.
		if outcome := tmux.OutcomeOf(err); (outcome == tmux.OutcomeUnconfirmed || outcome == tmux.OutcomeNotSubmitted) &&
			l.confirmPaneVanished(ctx, tmuxName) {
			l.failStartBestEffort(ctx, sessionID, agentSessionID, tmuxName, reason, pane)
			return "", err
		}
		// "Not delivered" must not mean "left at the prompt". OutcomeNotSubmitted
		// is the verifier's verdict that nothing was submitted while a composer
		// was drawn and holding the payload — which for the account-switch notice
		// is precisely the pending composer line BOS-1135 exists to remove, and
		// worse, the next Enter anyone presses would submit a stale housekeeping
		// message. So clear it before accepting the launch. Reaching here means the
		// probe above did not prove the pane gone, so there is still a composer
		// worth clearing.
		//
		// Only that outcome. Queued, blocked-by-modal and composer-occupied leave
		// none of this send at the prompt (the payload is in the agent's queue, or
		// nothing was typed at all and any draft there is someone else's),
		// and unconfirmed means the pane state is UNKNOWN — the payload may
		// already be running, and C-u into that is a stray keystroke into a pane
		// this code cannot see.
		if tmux.OutcomeOf(err) == tmux.OutcomeNotSubmitted {
			l.clearUndeliveredNotice(ctx, sessionID, agentSessionID, tmuxName, input.render(cmdResp.GetCommandPrefix()))
		}
		l.logger.Warn().Err(err).
			Str("session", sessionID).
			Str("agentSessionID", agentSessionID).
			Str("tmuxSession", tmuxName).
			Msg("optional chat notice not delivered; the pane was not proven gone and the launch stands")
	}

	l.persistFreshProviderSessionID(ctx, client, sess.WorktreePath, agentSessionID, tmuxName, launchedAt, resuming)
	return agentSessionID, nil
}

// persistFreshProviderSessionID binds a newly-created bossd chat to the
// provider's own session id when the runner exposes one. The association is
// best-effort: the pane is usable even when an agent's local session store is
// temporarily unavailable, and a failure to discover it must not turn a
// successful launch into an orphaned or failed chat.
func (l *Lifecycle) persistFreshProviderSessionID(ctx context.Context, client agent.RunnerClient, worktreePath, agentSessionID, tmuxName string, launchedAt time.Time, resuming bool) {
	if resuming || client == nil {
		return
	}

	// Resolve against THIS chat's own pane. Without a pane pid the codex plugin
	// can only run its (work_dir, launched_after) time-window scan, which goes
	// ambiguous the moment a sibling chat exists in the same worktree — the
	// ambiguity that left two thirds of codex chats with no provider id, so
	// every reopen silently started a fresh conversation (BOS-1144). A tmux
	// failure or a zero pid leaves PanePid unset and the scan runs exactly as
	// before: weaker resolution, never a failed launch.
	panePID := 0
	if l.tmux != nil && tmuxName != "" {
		pid, err := l.tmux.PanePID(ctx, tmuxName)
		switch {
		case err != nil:
			l.logger.Debug().Err(err).
				Str("agentSessionID", agentSessionID).
				Str("tmuxSession", tmuxName).
				Msg("pane pid unavailable; provider session id resolution falls back to the time-window scan")
		case pid > 0:
			panePID = pid
		}
	}

	// tmux reports a detached pane as soon as it starts, but providers such as
	// OpenCode write their session row during startup. Keep the launch usable
	// while polling briefly so a normal slow startup does not permanently lose
	// the provider id needed for a later --session resume.
	resolveCtx, cancel := context.WithTimeout(ctx, freshProviderSessionIDResolveDeadline)
	defer cancel()

	for {
		resp, err := client.ResolveInteractiveSessionID(resolveCtx,
			newResolveInteractiveSessionIDRequest(worktreePath, agentSessionID, panePID, launchedAt))
		if err == nil {
			providerSessionID := resp.GetSessionId()
			if resp != nil && resp.GetFound() && providerSessionID != "" && providerSessionID != agentSessionID {
				l.bindProviderSessionID(ctx, agentSessionID, providerSessionID)
				return
			}
		}

		select {
		case <-resolveCtx.Done():
			if err != nil && !errors.Is(resolveCtx.Err(), context.Canceled) {
				l.logger.Warn().Err(err).Str("agentSessionID", agentSessionID).Msg("resolve fresh provider session id failed")
			}
			// Only the foreground budget running out earns a background retry.
			// A cancelled parent means the caller (or the daemon) is going
			// away, and spawning a minute-long poller into that is noise.
			if errors.Is(resolveCtx.Err(), context.DeadlineExceeded) {
				l.startBackgroundProviderSessionIDDiscovery(client, worktreePath, agentSessionID, tmuxName, panePID, launchedAt)
			}
			return
		case <-time.After(freshProviderSessionIDResolveInterval):
		}
	}
}

// newResolveInteractiveSessionIDRequest builds the launch-path resolution
// request. Both discovery fields are conditional on purpose: a zero PanePid and
// a nil LaunchedAfter are the "no pane, scan the whole window" shape the legacy
// callers already send, so a tmux miss degrades to the old behaviour rather
// than sending a pid of 0 that reads as a real pid.
func newResolveInteractiveSessionIDRequest(worktreePath, agentSessionID string, panePID int, launchedAt time.Time) *bossanovav1.ResolveInteractiveSessionIDRequest {
	req := &bossanovav1.ResolveInteractiveSessionIDRequest{
		WorkDir:            worktreePath,
		RequestedSessionId: agentSessionID,
	}
	if panePID > 0 && panePID <= math.MaxInt32 {
		req.PanePid = int32(panePID)
	}
	if !launchedAt.IsZero() {
		req.LaunchedAfter = timestamppb.New(launchedAt)
	}
	return req
}

// bindProviderSessionID persists a discovered provider session id under the
// BOS-290 never-overwrite invariant.
func (l *Lifecycle) bindProviderSessionID(ctx context.Context, agentSessionID, providerSessionID string) {
	if l.agentChats == nil {
		return
	}
	// Fresh context for the persist: ctx here is the discovery budget, which
	// the resolution that produced this id may have all but spent. Throwing
	// away a found id because the budget that bounded the search also bounded
	// the write is exactly the failure this avoids (the same reasoning as
	// server.backfillLateProviderSessionID).
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), providerSessionIDPersistTimeout)
	defer cancel()

	// Never overwrite an id another path (wake, attach-time discovery, legacy
	// backfill) may have bound while this one was resolving — the BOS-290
	// invariant the other write sites enforce. Re-read the row from the store
	// rather than trusting a pointer captured before the poll.
	//
	// A read error is deliberately NOT a reason to skip the write: the id in
	// hand is still the best anyone has, and dropping it because of a transient
	// store error would recreate the unbound-chat defect this fixes.
	if current, err := l.agentChats.GetByAgentSessionID(persistCtx, agentSessionID); err == nil &&
		current != nil && current.ProviderSessionID != nil && *current.ProviderSessionID != "" {
		return
	}

	if err := l.agentChats.UpdateProviderSessionID(persistCtx, agentSessionID, &providerSessionID); err != nil {
		l.logger.Warn().Err(err).
			Str("agentSessionID", agentSessionID).
			Str("providerSessionID", providerSessionID).
			Msg("persist fresh provider session id failed")
	}
}

// startBackgroundProviderSessionIDDiscovery continues launch-path discovery
// past the foreground deadline. It runs under safego.Go so a panic in the loop
// cannot take the daemon down, and the returned done channel is retained on the
// Lifecycle so callers (and tests) can join the goroutine deterministically
// instead of sleeping.
func (l *Lifecycle) startBackgroundProviderSessionIDDiscovery(client agent.RunnerClient, worktreePath, agentSessionID, tmuxName string, panePID int, launchedAt time.Time) {
	timeout := backgroundProviderSessionIDResolveTimeout
	interval := backgroundProviderSessionIDResolveInterval
	if client == nil || timeout <= 0 || interval <= 0 {
		return
	}

	done := safego.Go(l.logger, func() {
		// Detached from the launch context on purpose: StartTmuxChat returns as
		// soon as the pane is usable, and its ctx is cancelled with the RPC.
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		lastReason := ""
		for {
			resp, err := client.ResolveInteractiveSessionID(ctx,
				newResolveInteractiveSessionIDRequest(worktreePath, agentSessionID, panePID, launchedAt))
			if err != nil {
				if ctx.Err() == nil {
					l.logger.Warn().Err(err).
						Str("agentSessionID", agentSessionID).
						Str("tmuxSession", tmuxName).
						Msg("background provider session id discovery failed")
				}
				return
			}
			if providerSessionID := resp.GetSessionId(); resp.GetFound() && providerSessionID != "" && providerSessionID != agentSessionID {
				l.bindProviderSessionID(ctx, agentSessionID, providerSessionID)
				return
			}
			if resp.GetAmbiguous() {
				l.logger.Warn().
					Str("agentSessionID", agentSessionID).
					Str("tmuxSession", tmuxName).
					Str("reason", resp.GetReason()).
					Msg("background provider session id discovery ambiguous")
				return
			}
			if reason := resp.GetReason(); reason != "" {
				lastReason = reason
			}

			select {
			case <-ctx.Done():
				l.logger.Warn().
					Str("agentSessionID", agentSessionID).
					Str("tmuxSession", tmuxName).
					Str("reason", lastReason).
					Msg("background provider session id discovery timed out")
				return
			case <-ticker.C:
			}
		}
	})

	l.providerSessionIDDiscoveryMu.Lock()
	l.providerSessionIDDiscoveryDone = done
	l.providerSessionIDDiscoveryMu.Unlock()
}

// WaitForBackgroundProviderSessionIDDiscovery blocks until the most recently
// started launch-path background discovery goroutine has exited, or until ctx
// is done. It is a no-op when no such goroutine has been started. This is what
// makes the retry a tracked step rather than fire-and-forget.
func (l *Lifecycle) WaitForBackgroundProviderSessionIDDiscovery(ctx context.Context) {
	l.providerSessionIDDiscoveryMu.Lock()
	done := l.providerSessionIDDiscoveryDone
	l.providerSessionIDDiscoveryMu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (l *Lifecycle) sendInputToLiveTmuxChat(ctx context.Context, sess *models.Session, client agent.RunnerClient, input ChatInput, chat *domain.AgentChat, resumeSessionID string, hookOpts HookOpts) (string, error) {
	agentSessionID := chat.AgentSessionID
	tmuxName := ""
	if chat.TmuxSessionName != nil {
		tmuxName = *chat.TmuxSessionName
	}
	// BuildInteractiveCommand supplies input-rendering metadata for a live pane;
	// its argv is never executed here. Do not prepare a launch-only MCP config or
	// enable its strict validation for this metadata-only request, and make no
	// project-trust decision (BOS-1562): project_trust stays UNSPECIFIED, so the
	// runner leaves whatever trust it already holds.
	cmdResp, err := client.BuildInteractiveCommand(ctx, &bossanovav1.BuildInteractiveCommandRequest{
		SessionId:      resumeSessionID,
		Resume:         true,
		WorktreePath:   sess.WorktreePath,
		LogPath:        l.agentLogPathFor(agentSessionID),
		InitialPrompt:  input.Prompt,
		InitialCommand: input.Command,
		// Provider-scoped, so it must not cross an agent boundary raw — the same
		// discipline the Effort line below already has (BOS-1281).
		Model:  EffectiveModelForAgent(sess.AgentName, sess.Model, chat.AgentName),
		Effort: EffectiveEffortForAgent(sess.AgentName, sess.EffectiveEffort, chat.AgentName),
	})
	if err != nil {
		return "", fmt.Errorf("build interactive command for session %s: %w", sess.ID, err)
	}
	if cmdResp == nil || len(cmdResp.Argv) == 0 {
		return "", grpcstatus.Errorf(codes.FailedPrecondition,
			"agent runner for session %s returned empty argv", sess.ID)
	}

	finalizeHookSupported, err := l.configureFinalizeHookForTmuxChat(ctx, client, sess.WorktreePath, sess.ID, agentSessionID, hookOpts)
	if err != nil {
		return "", err
	}
	if !finalizeHookSupported {
		l.armTmuxCompletionForHooklessTmux(sess.ID, agentSessionID, tmuxName)
	}

	l.logger.Info().
		Str("session", sess.ID).
		Str("agentSessionID", agentSessionID).
		Str("tmuxSession", tmuxName).
		Msg("resuming agent inside existing tmux")

	// Existing panes cannot consume startup input via argv; always inject the
	// rendered input into the live prompt.
	receiptKey := agentSessionID
	if chat.ProviderSessionID != nil && *chat.ProviderSessionID != "" {
		receiptKey = *chat.ProviderSessionID
	}
	if err := l.injectTmuxChatInput(ctx, tmuxName, l.agentLogPathFor(agentSessionID), false, input, cmdResp, client, chat.AgentName, receiptKey, sess.ID, agentSessionID); err != nil {
		return "", err
	}
	return agentSessionID, nil
}

// chatByProviderSessionID resolves a resume target named by a PROVIDER session
// id instead of by bossd's own agent_session_id, for this session only.
//
// GetByAgentSessionID keys on agent_session_id alone, so it cannot see a
// provider id; liveChatMatchesResumeTarget does accept one, but it is only
// consulted once a live pane has been found. Callers that resume by provider id
// — repairResumeSessionID hands the repair plugin's codex iterations exactly
// that — therefore had no way to name their own chat once its pane had exited.
//
// The scan is deliberately scoped to the session: provider_session_id is
// indexed but NOT unique and is nullable (20260511120000_add_agent_chat_-
// provider_session_id), so an unscoped lookup could straddle sessions. More than
// one match even inside one session is refused rather than guessed at — picking
// one is the duplicate-live-chat hazard switchResumeID documents. Returns
// (nil, nil) when nothing matches, which the caller turns into the Step 3b
// refusal.
func (l *Lifecycle) chatByProviderSessionID(ctx context.Context, sessionID, providerSessionID string) (*domain.AgentChat, error) {
	if providerSessionID == "" {
		return nil, nil
	}
	chats, err := l.agentChats.ListBySession(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list chats for session %s: %w", sessionID, err)
	}
	var match *domain.AgentChat
	matches := 0
	for _, chat := range chats {
		if chat == nil || chat.ProviderSessionID == nil || *chat.ProviderSessionID != providerSessionID {
			continue
		}
		matches++
		match = chat
	}
	if matches > 1 {
		return nil, grpcstatus.Errorf(codes.FailedPrecondition,
			"session %s has %d chats carrying provider session id %s; refusing to guess which one to resume",
			sessionID, matches, providerSessionID)
	}
	return match, nil
}

func liveChatMatchesResumeTarget(chat *domain.AgentChat, resumeSessionID string) bool {
	if chat == nil || resumeSessionID == "" {
		return false
	}
	if chat.AgentSessionID == resumeSessionID {
		return true
	}
	return chat.ProviderSessionID != nil && *chat.ProviderSessionID == resumeSessionID
}

// injectTmuxChatInput delivers input into the live tmux composer. The Command vs
// Prompt field selects the delivery mechanics (literal send-keys for a boss
// command, bracketed paste for raw text); input.Delivery selects the intent —
// DeliverySubmit types/pastes then presses Enter and verifies the payload left
// the composer, while DeliveryPrefillOnly (the zero value) delivers into the
// composer and stops there so the composer owner submits.
//
// A new Codex pane with a multi-line prompt also waits for Codex's raw
// bracketed-paste enable sequence before SendPlan. Existing panes have already
// completed that startup handshake, so they must not re-read a potentially
// large historical pane log on every live message.
//
// Both halves of the BOS-600 readiness gate apply here. Row-anchored composer
// resolution lives inside waitForReadyMarker, which every arm below funnels
// through, so a marker glyph drawn mid-row does not read as ready. The
// agent-grammar half — the ModalDetector — is bound per call from the chat's own
// runner client, which is why this function takes one: the daemon holds a single
// long-lived tmux.Client shared by every chat, so the caller is the only layer
// that knows which agent owns this pane.
//
// The second half is here because row-anchoring alone does NOT refuse the
// incident BOS-600 was opened for, and BOS-894 settled that by capturing the
// pane instead of reasoning about it. codex's "Update available!" interstitial
// draws row 1 as "› 1. Update now" — its own composer glyph — so
// composerRowIndex resolves it as a live input row, delivery types its payload,
// and the Enter that follows selects "Update now": codex reinstalls itself over
// the running binary and the pane dies with the chat in it. The capture is
// committed at plugins/bossd-plugin-codex/testdata/panes/update_interstitial.txt
// and regenerated by capture-update-interstitial.sh beside it; the grammar that
// recognises it is hasCodexBootInterstitial in that plugin.
//
// The rule that produced this is worth keeping, because it is what an earlier
// version of this comment got right while getting the conclusion wrong: capture
// the rendering first, and where it has not been captured, disclose the gap
// rather than guess at what the pane looks like. The gap that comment disclosed
// was real; what closed it was going and capturing the screen.
//
// Claude's folder-trust boot screen is also covered by the claude plugin's
// statusdetect.IsFolderTrustPrompt clause. Other Claude boot screens, including
// the onboarding theme picker, remain unverified and are not covered.
//
// Cost, since an earlier reading of this path over-estimated it: the detector is
// probed at most once per readiness wait — on the capture that resolved a
// composer row, or on the last capture when the deadline expires — not once per
// poll tick. A nil client (no plugin loaded) yields a nil detector and the
// pre-BOS-600 behaviour, and a detector that errors is read as "not a modal", so
// neither becomes a new way for session start to fail.
func (l *Lifecycle) injectTmuxChatInput(ctx context.Context, tmuxName, logPath string, newPane bool, input ChatInput, cmdResp *bossanovav1.BuildInteractiveCommandResponse, client agent.RunnerClient, agentName, receiptKey, sessionID, agentSessionID string) error {
	prompt := input.render(cmdResp.GetCommandPrefix())
	marker := cmdResp.GetReadyMarker()
	detector := agent.NewModalPaneChecker(client, agentName, l.logger)
	if newPane && agentName == "codex" && input.Command == "" && strings.ContainsAny(prompt, "\r\n") {
		if err := l.tmux.WaitForBracketedPaste(ctx, logPath); err != nil {
			return fmt.Errorf("wait for codex bracketed-paste readiness: %w", err)
		}
	}
	if input.Delivery == DeliverySubmit {
		hooks := tmux.SendHooks{}
		if receiptKey != "" && (agentName == "" || agentName == "claude") {
			since := time.Now()
			release := l.deliveryReceipts.expect(receiptKey)
			defer release()
			hooks.Submitted = func() bool { return l.deliveryReceipts.receivedSince(receiptKey, since) }
		}
		var err error
		kind := "plan"
		if input.Command != "" {
			kind = "command"
			err = l.tmux.SendLineWithHooks(ctx, tmuxName, prompt, marker, detector, hooks)
		} else {
			err = l.tmux.SendPlanWithHooks(ctx, tmuxName, prompt, marker, detector, hooks)
		}
		if tmux.OutcomeOf(err) == tmux.OutcomeQueued {
			l.logger.Warn().Err(err).
				Str("session", sessionID).
				Str("agentSessionID", agentSessionID).
				Str("tmuxSession", tmuxName).
				Bool("receiptWired", hooks.Submitted != nil).
				Str("outcome", tmux.OutcomeOf(err).String()).
				Msg("agent accepted the input behind a running turn; a queued duplicate is possible")
			return nil
		}
		if err != nil {
			return fmt.Errorf("send %s to tmux session %q: %w", kind, tmuxName, err)
		}
		return nil
	}

	if input.Command != "" {
		if err := l.tmux.PrefillLineWithModal(ctx, tmuxName, prompt, marker, detector); err != nil {
			return fmt.Errorf("prefill command to tmux session %q: %w", tmuxName, err)
		}
		return nil
	}
	if err := l.tmux.PrefillPlanWithModal(ctx, tmuxName, prompt, marker, detector); err != nil {
		return fmt.Errorf("prefill plan to tmux session %q: %w", tmuxName, err)
	}
	return nil
}

func (l *Lifecycle) configureFinalizeHookForTmuxChat(ctx context.Context, client agent.RunnerClient, workDir, sessionID, agentSessionID string, hookOpts HookOpts) (bool, error) {
	if hookOpts.Token == "" {
		return true, nil
	}
	if l.hookPort == 0 {
		return false, grpcstatus.Errorf(codes.FailedPrecondition,
			"hook port not configured: SetHookPort must be called before StartTmuxChat with a hook token")
	}
	resp, err := client.ConfigureFinalizeHook(ctx, &bossanovav1.ConfigureFinalizeHookRequest{
		WorkDir:        workDir,
		SessionId:      sessionID,
		AgentSessionId: agentSessionID,
		HookToken:      hookOpts.Token,
		HookPort:       clampInt32(l.hookPort),
	})
	if err != nil {
		return false, fmt.Errorf("configure finalize hook for run %s: %w", agentSessionID, err)
	}
	return resp.GetIsSupported(), nil
}

// clearUndeliveredNotice wipes an optional payload the submit verifier proved
// was never submitted off the live composer, so the pane comes back genuinely
// empty rather than pre-loaded with a housekeeping line nobody asked for.
//
// It is best-effort by design, and the failure it tolerates is narrow: the only
// way the clear can fail is that C-u could not empty a composer the verifier's
// OWN bounded clear dance already failed to empty, or that the pane could not be
// read. The alternative on that path — treating it as fatal — would run
// failStartBestEffort, which KILLS a pane that is up, correctly wired, and bound
// to the account the switch just moved it to. A stray line in a working
// composer is strictly less harm than destroying a completed switch, and the
// non-fatal contract is itself a named acceptance criterion of BOS-1135. So it
// logs loudly and lets the launch stand.
//
// It runs on a detached, bounded context for the same reason failStartBestEffort
// does: this path is most often reached because the caller's own budget expired
// during the submit verification, and a clear issued on that dead context would
// be an instant no-op precisely when it is needed.
func (l *Lifecycle) clearUndeliveredNotice(ctx context.Context, sessionID, agentSessionID, tmuxName, payload string) {
	if l.tmux == nil || tmuxName == "" || payload == "" {
		return
	}
	detach.Cleanup(ctx, detach.CleanupBudget, func(clearCtx context.Context) {
		if err := l.tmux.ClearComposer(clearCtx, tmuxName, payload); err != nil {
			l.logger.Warn().Err(err).
				Str("session", sessionID).
				Str("agentSessionID", agentSessionID).
				Str("tmuxSession", tmuxName).
				Msg("undelivered chat notice could not be cleared; it may still be pending in the composer")
		}
	})
}

// confirmPaneVanished asks tmux directly whether the pane is still there, and
// answers true ONLY on a definite "no such session".
//
// An indeterminate probe answers false, deliberately. The readiness gate already
// sets that discipline (ready_marker.go acts only on probeErr == nil && !alive):
// the caller's remedy on this path is failStartBestEffort, which KILLS the pane,
// so a tmux hiccup that merely failed to answer must never be promoted into
// destroying a chat that is working. Under-reacting here costs a stale row that
// the status poller already hides; over-reacting costs a completed switch.
//
// It runs on a detached, bounded context for the same reason its two neighbours
// do: this path is most often reached because the caller's own budget expired
// during verification, and a probe issued on that dead context would report
// nothing precisely when it is needed.
func (l *Lifecycle) confirmPaneVanished(ctx context.Context, tmuxName string) bool {
	if l.tmux == nil || tmuxName == "" {
		return false
	}
	vanished := false
	detach.Cleanup(ctx, detach.CleanupBudget, func(probeCtx context.Context) {
		if alive, probeErr := l.tmux.HasSessionStatus(probeCtx, tmuxName); probeErr == nil && !alive {
			vanished = true
		}
	})
	return vanished
}

// failStartBestEffort tears down a tmux session created by a failing
// StartTmuxChat AND stamps the agent_chats row with a short reason so
// the row stays visible in the chat list as a "(failed to start)"
// entry. Replaces the previous teardown shape that deleted the row —
// that made hammer-looping failures (e.g. repair on a PR with a 5×
// SendPlan timeout per minute) silently invisible to the operator.
//
// Best-effort: both the tmux kill and the DB stamp log on failure but
// never bubble up, because the caller is already on a failure path and
// has its own error to surface.
//
// Why both halves are detached: the failure being recorded is most often the
// caller's own context expiring, and a stamp issued on a dead context is
// refused by the store — leaving the row still pointing at a pane that is gone,
// which is the "silently vanished chat" this stamp exists to replace (BOS-897).
// The kill half detaches inside killTmuxChatBestEffort; the stamp does so here.
func (l *Lifecycle) failStartBestEffort(ctx context.Context, sessionID, agentSessionID, tmuxName, reason string, captured ...*failedStartPane) {
	var pane *failedStartPane
	if len(captured) > 0 {
		pane = captured[0]
	}
	if pane == nil {
		pane = l.captureFailedStartPane(ctx, tmuxName)
	}
	l.logFailedStartPane(sessionID, agentSessionID, tmuxName, reason, pane)
	l.killTmuxChatBestEffort(ctx, sessionID, agentSessionID, tmuxName)
	detach.Cleanup(ctx, detach.CleanupBudget, func(stampCtx context.Context) {
		if markErr := l.agentChats.MarkStartFailed(stampCtx, agentSessionID, reason); markErr != nil {
			l.logger.Warn().Err(markErr).
				Str("session", sessionID).
				Str("agentSessionID", agentSessionID).
				Str("reason", reason).
				Msg("failed to mark agent_chat row as start-failed; row may still show as live")
		}
	})
}

// recordFailedStartChat ensures an agent_chats row exists for a StartTmuxChat
// spawn whose tmux launch failed BEFORE the normal Step-7 row creation, and
// stamps its StartError so the failure surfaces as a "(failed to start)" chat
// entry (boss show / the TUI / external clients) instead of only being logged.
// A resume reuses an existing row (still present at the failure point), so we
// stamp that in place rather than inserting a duplicate; a fresh launch has no
// row yet, so we create one first via the same store method the happy path
// uses. Best-effort: store errors are logged, never returned — the caller
// already carries the primary tmux error.
//
// Why the whole trio is detached, under ONE derived context: the switch route
// reaches StartTmuxChat under the switch's respawn budget, and that budget can
// expire inside the tmux launch above just as it can inside the readiness wait.
// On the caller's context the LOOKUP is then the first thing to fail, so the
// function takes its `default` arm and returns having written nothing at all —
// the row keeps pointing at a pane that never came up, which is precisely the
// invisible failure this helper exists to prevent (BOS-897).
func (l *Lifecycle) recordFailedStartChat(ctx context.Context, sessionID, agentSessionID, agentName, title string, role domain.AgentChatRole, reason string) {
	detach.Cleanup(ctx, detach.CleanupBudget, func(recordCtx context.Context) {
		existing, err := l.agentChats.GetByAgentSessionID(recordCtx, agentSessionID)
		switch {
		case err == nil && existing != nil:
			// Row already exists (resume path); stamp it in place below.
		case errors.Is(err, domain.ErrNotFound):
			// A failed launch is not new work, so pending finish/archive requests stand.
			if _, createErr := l.agentChats.Create(recordCtx, db.CreateAgentChatParams{
				SessionID:      sessionID,
				AgentSessionID: agentSessionID,
				AgentName:      agentName,
				Title:          title,
				Role:           role,
			}); createErr != nil {
				l.logger.Warn().Err(createErr).
					Str("session", sessionID).
					Str("agentSessionID", agentSessionID).
					Msg("record failed-start chat: create row failed; tmux launch failure will be invisible")
				return
			}
		default:
			l.logger.Warn().Err(err).
				Str("session", sessionID).
				Str("agentSessionID", agentSessionID).
				Msg("record failed-start chat: lookup failed; tmux launch failure will be invisible")
			return
		}
		if markErr := l.agentChats.MarkStartFailed(recordCtx, agentSessionID, reason); markErr != nil {
			l.logger.Warn().Err(markErr).
				Str("session", sessionID).
				Str("agentSessionID", agentSessionID).
				Str("reason", reason).
				Msg("record failed-start chat: mark start-failed failed; row may not show the failure reason")
		}
	})
}

// findLiveTmuxChat scans the session's existing agent_chats rows for an
// entry whose tmux_session_name is still alive. It returns:
//
//   - (chat, true, nil) when a live tmux chat is found.
//   - (nil, false, nil) when no row matches OR the rows that exist have a
//     stale tmux name (those rows have their tmux_session_name cleared
//     as a side effect so they no longer count toward idempotency, but
//     the rows themselves are preserved as historical chat-list
//     entries — eg. completed repair runs the operator should still be
//     able to see).
//   - (nil, false, err) when ListBySession itself fails.
//
// When resumeTargetID is set and that chat is live, it is returned even if a
// newer chat is live too: a resume must land in its own pane rather than be
// reported as blocked by a sibling, which would let a caller that then starts
// beside the sibling relaunch a pane that is still running.
//
// Best-effort: if clearing a stale row's tmux_session_name fails, we log
// and continue — the caller will create a new agent_chats row anyway,
// and the next sweep can retry the unlink.
func (l *Lifecycle) findLiveTmuxChat(ctx context.Context, sessionID, resumeTargetID string) (*domain.AgentChat, bool, error) {
	chats, err := l.agentChats.ListBySession(ctx, sessionID)
	if err != nil {
		return nil, false, fmt.Errorf("list chats for session %s: %w", sessionID, err)
	}
	var firstLive *domain.AgentChat
	for _, chat := range chats {
		if chat.TmuxSessionName == nil || *chat.TmuxSessionName == "" {
			continue
		}
		if l.tmux.HasSession(ctx, *chat.TmuxSessionName) {
			if resumeTargetID == "" || liveChatMatchesResumeTarget(chat, resumeTargetID) {
				return chat, true, nil
			}
			if firstLive == nil {
				firstLive = chat
			}
			continue
		}
		// Stale tmux name — clear it so a retry can mint a fresh
		// agent_session_id and tmux session. The row itself is preserved
		// so the chat list still surfaces the historical run; only the
		// pointer to a now-dead tmux session is removed.
		if updErr := l.agentChats.UpdateTmuxSessionName(ctx, chat.AgentSessionID, nil); updErr != nil {
			l.logger.Warn().Err(updErr).
				Str("session", sessionID).
				Str("agentSessionID", chat.AgentSessionID).
				Msg("failed to clear stale tmux_session_name during idempotency cleanup")
		}
	}
	if firstLive != nil {
		return firstLive, true, nil
	}
	return nil, false, nil
}

// ReclaimRepairChat kills the tmux pane backing an idle agent-owned chat and
// marks its row so the next repair sweep can respawn. It is the reclaim RPC's
// and the run watchdog's path; see reclaimAgentChat for the guards.
func (l *Lifecycle) ReclaimRepairChat(ctx context.Context, sessionID, agentSessionID, reason string) (ReclaimRepairChatResult, error) {
	if reason == "" {
		reason = "reclaimed stale repair chat"
	}
	return l.reclaimAgentChat(ctx, sessionID, agentSessionID, reason)
}

// ReplaceBlockingChatForRepair kills the idle agent-owned chat blocking a
// repair launch (a build, repair or verify chat) and marks its row; see
// reclaimAgentChat for the guards.
func (l *Lifecycle) ReplaceBlockingChatForRepair(ctx context.Context, sessionID, agentSessionID, reason string) (ReclaimRepairChatResult, error) {
	return l.reclaimAgentChat(ctx, sessionID, agentSessionID, reason)
}

// reclaimAgentChat enforces the arg, session and role guards and verifies tmux
// liveness before killing. Only an agent-owned chat (build, repair, verify) may
// be killed: an operator chat, or a legacy chat whose role is unknown, is
// refused with ErrRepairChatNotReclaimable whatever its title says. It does not
// decide displaceability itself: whether the chat is idle enough is evaluated
// by the host layer from the chat tracker (BOS-153). When tmux reports the pane
// alive the caller has already judged it displaceable, so we kill.
func (l *Lifecycle) reclaimAgentChat(ctx context.Context, sessionID, agentSessionID, reason string) (ReclaimRepairChatResult, error) {
	if sessionID == "" {
		return ReclaimRepairChatResult{}, fmt.Errorf("session_id is required")
	}
	if agentSessionID == "" {
		return ReclaimRepairChatResult{}, fmt.Errorf("agent_session_id is required")
	}
	if l.agentChats == nil {
		return ReclaimRepairChatResult{}, fmt.Errorf("agent chat store not configured")
	}

	chat, err := l.agentChats.GetByAgentSessionID(ctx, agentSessionID)
	if err != nil {
		return ReclaimRepairChatResult{}, err
	}
	if chat == nil {
		return ReclaimRepairChatResult{}, fmt.Errorf("agent chat not found for agent_session_id %q", agentSessionID)
	}
	if chat.SessionID != sessionID {
		return ReclaimRepairChatResult{}, fmt.Errorf("%w: chat session %s requested session %s", ErrRepairChatSessionMismatch, chat.SessionID, sessionID)
	}
	if !chat.Role.IsAgentOwned() {
		return ReclaimRepairChatResult{}, fmt.Errorf("%w: chat %s has role %s (title %q); only build, repair and verify chats are reclaimed", ErrRepairChatNotReclaimable, agentSessionID, roleLabel(chat.Role), chat.Title)
	}

	result := ReclaimRepairChatResult{Reclaimed: true}
	if chat.TmuxSessionName != nil && *chat.TmuxSessionName != "" {
		result.TmuxSessionName = *chat.TmuxSessionName
		if l.tmux == nil {
			return ReclaimRepairChatResult{}, fmt.Errorf("%w: tmux client not configured; cannot verify chat %s is dead", ErrRepairChatActive, result.TmuxSessionName)
		}
		tmuxAlive, tmuxErr := l.tmux.HasSessionStatus(ctx, result.TmuxSessionName)
		if tmuxErr != nil {
			return ReclaimRepairChatResult{}, fmt.Errorf("%w: cannot verify tmux session %s liveness: %w", ErrRepairChatActive, result.TmuxSessionName, tmuxErr)
		}
		if tmuxAlive {
			l.logger.Info().
				Str("session", sessionID).
				Str("agentSessionID", agentSessionID).
				Str("role", string(chat.Role)).
				Str("tmuxSession", result.TmuxSessionName).
				Str("reason", reason).
				Msg("reclaiming idle agent chat: killing live tmux pane")
			if err := l.tmux.KillSession(ctx, result.TmuxSessionName); err != nil {
				return ReclaimRepairChatResult{}, fmt.Errorf("kill chat tmux session %s: %w", result.TmuxSessionName, err)
			}
		}
	}
	if err := l.agentChats.MarkReclaimed(ctx, agentSessionID, reason); err != nil {
		return ReclaimRepairChatResult{}, err
	}
	return result, nil
}

func roleLabel(r domain.AgentChatRole) string {
	if r == domain.AgentChatRoleUnknown {
		return "unknown"
	}
	return string(r)
}

// KillChatTmuxSession tears down the tmux-backed chat identified by
// agentSessionID and only clears the chat row's tmux pointer after that tmux
// session is gone.
func (l *Lifecycle) KillChatTmuxSession(ctx context.Context, sessionID, agentSessionID string) error {
	if l.agentChats == nil {
		return fmt.Errorf("agent chat store not configured")
	}
	chat, err := l.agentChats.GetByAgentSessionID(ctx, agentSessionID)
	if err != nil {
		return fmt.Errorf("get agent chat %s: %w", agentSessionID, err)
	}
	if chat == nil {
		return fmt.Errorf("agent chat not found for agent_session_id %q", agentSessionID)
	}
	if chat.SessionID != sessionID {
		return fmt.Errorf("agent chat %s belongs to session %s, want %s", agentSessionID, chat.SessionID, sessionID)
	}
	if chat.TmuxSessionName == nil || *chat.TmuxSessionName == "" {
		return nil
	}
	tmuxName := *chat.TmuxSessionName
	if l.tmux == nil || !l.tmux.Available(ctx) {
		return fmt.Errorf("tmux unavailable: cannot tear down chat tmux session %s", tmuxName)
	}
	if err := l.tmux.KillSession(ctx, tmuxName); err != nil {
		return fmt.Errorf("kill chat tmux session %s: %w", tmuxName, err)
	}
	if err := l.agentChats.UpdateTmuxSessionName(ctx, agentSessionID, nil); err != nil {
		return fmt.Errorf("clear chat tmux session name for %s: %w", agentSessionID, err)
	}
	return nil
}

// idleReapPointerRestoreTimeout bounds the compensating pointer write that
// follows a failed idle kill. It runs on a detached context, so it needs a
// deadline of its own.
//
// It is deliberately NOT detach.CleanupBudget, and the call site below is
// deliberately still a hand-rolled WithTimeout(WithoutCancel(ctx), …) pair,
// even though both spellings of the same five seconds now sit in this one file.
// BOS-952 converted the three cleanups whose budget constants it enumerated;
// this one was outside that scope and is left for the change that next touches
// it. Recorded here rather than left silent because the alternative — a reader
// finding two shapes side by side with nothing saying why — is how the prose
// obligation this package exists to retire got established in the first place.
// If you are editing this path, convert it: detach.Cleanup(ctx,
// detach.CleanupBudget, …) is the same call with one fewer thing to remember.
const idleReapPointerRestoreTimeout = 5 * time.Second

// ReapIdleChatTmuxSession tears down the pane of a chat that has gone idle
// (BOS-886), CLEARING the chat row's tmux pointer before killing the pane —
// the opposite order to KillChatTmuxSession, deliberately.
//
// The two orders answer different questions. KillChatTmuxSession is a teardown
// whose caller is waiting on the pane actually being gone, so it clears only
// once that is true. This one is an unattended sweep, and the state it must
// never leave behind is a POINTED chat row whose pane is dead: the session
// guard reads exactly that pair as "the agent exited" and finalizes the
// session. Killing first and failing to clear produces that pair; clearing
// first and failing to kill produces a cleared pointer with a live pane.
//
// Nothing else collects that stray pane, so this routine must not leave one
// behind. The orphan path still whitelists the name — accountedFor recomputes
// ChatSessionName for every routable chat, and clearing the pointer does not
// make a chat unroutable — and the idle path cannot re-fire either, because
// the poller only polls POINTED chats: with the pointer gone the tracker entry
// ages out, and an absent entry means unknown, never idle (D2). So a failed
// kill RESTORES the pointer before returning, putting the row back in the
// state the next sweep can retry from.
//
// paneName is the pane the sweep classified, passed in rather than re-read
// here so the destructive call is bound to the identity that was proven:
// resolveChatOwners claims both a chat's recorded pointer and its recomputed
// name, so a row whose two legs disagree could otherwise be judged on one name
// and torn down on another. A pointer that is absent or names a different pane
// is a mismatch, and a mismatch is an error — never the silent success that
// would let the sweep count and log a reap that never happened.
//
// Every failure returns an error, and the caller must treat an error as a reap
// that did not happen and retry on its next sweep rather than logging and
// forgetting it.
func (l *Lifecycle) ReapIdleChatTmuxSession(ctx context.Context, sessionID, agentSessionID, paneName string) error {
	if l.agentChats == nil {
		return fmt.Errorf("agent chat store not configured")
	}
	if paneName == "" {
		return fmt.Errorf("no pane name given for idle reap of agent chat %s", agentSessionID)
	}
	chat, err := l.agentChats.GetByAgentSessionID(ctx, agentSessionID)
	if err != nil {
		return fmt.Errorf("get agent chat %s: %w", agentSessionID, err)
	}
	if chat == nil {
		return fmt.Errorf("agent chat not found for agent_session_id %q", agentSessionID)
	}
	if chat.SessionID != sessionID {
		return fmt.Errorf("agent chat %s belongs to session %s, want %s", agentSessionID, chat.SessionID, sessionID)
	}
	if chat.TmuxSessionName == nil || *chat.TmuxSessionName == "" {
		return fmt.Errorf("agent chat %s has no tmux pane pointer, want %q", agentSessionID, paneName)
	}
	tmuxName := *chat.TmuxSessionName
	if tmuxName != paneName {
		return fmt.Errorf("agent chat %s points at tmux session %q, want %q", agentSessionID, tmuxName, paneName)
	}
	// Checked before the clear so an unavailable tmux does not orphan the
	// pointer: with no way to kill the pane there is nothing to clear for.
	if l.tmux == nil || !l.tmux.Available(ctx) {
		return fmt.Errorf("tmux unavailable: cannot reap idle chat tmux session %s", tmuxName)
	}
	if err := l.agentChats.UpdateTmuxSessionName(ctx, agentSessionID, nil); err != nil {
		return fmt.Errorf("clear chat tmux session name for %s: %w", agentSessionID, err)
	}
	if err := l.tmux.KillSession(ctx, tmuxName); err != nil {
		// Put the pointer back: the pane is probably still up, and a cleared
		// pointer would strand it beyond the reach of either reaper path.
		//
		// On a context detached from the caller's, mirroring
		// killSpawnedChatPaneBestEffort. The likeliest way to reach this branch
		// is the sweep context being cancelled at daemon shutdown: KillSession
		// only reports failure once it has failed to prove the pane gone, and a
		// dead context fails both the kill and the liveness probe. Restoring on
		// that same context would fail immediately too, leaving precisely the
		// cleared-pointer-live-pane pair this compensation exists to prevent.
		restoreCtx, cancelRestore := context.WithTimeout(context.WithoutCancel(ctx), idleReapPointerRestoreTimeout)
		defer cancelRestore()

		// "Probably" is the whole reason for this probe. A failed kill is not
		// the same fact as a live pane: KillSession also reports failure when
		// the kill LANDED and only its confirming has-session lost the race
		// with the dying context. Restoring blind in that case points a live
		// row at a dead pane, and the guard child reads exactly that pair as
		// the agent having exited and finalizes the session — the opposite
		// mistake to stranding, and the more visible one.
		//
		// The probe runs on the detached context precisely because the
		// caller's is the one that just failed. Only a definite "gone" cancels
		// the restore; an error or a live pane both restore, because the harm
		// this compensation exists to prevent is the one we cannot see.
		if alive, statusErr := l.tmux.HasSessionStatus(restoreCtx, tmuxName); statusErr == nil && !alive {
			l.logger.Info().
				Str("session", sessionID).
				Str("agentSessionID", agentSessionID).
				Str("tmuxSession", tmuxName).
				Msg("idle kill reported failure but the pane is gone; leaving the chat tmux pointer cleared")
			return fmt.Errorf("kill idle chat tmux session %s: %w", tmuxName, err)
		}
		if restoreErr := l.agentChats.UpdateTmuxSessionName(restoreCtx, agentSessionID, &tmuxName); restoreErr != nil {
			l.logger.Error().Err(restoreErr).
				Str("session", sessionID).
				Str("agentSessionID", agentSessionID).
				Str("tmuxSession", tmuxName).
				Msg("could not restore the chat tmux pointer after a failed idle kill; the pane is stranded")
		}
		return fmt.Errorf("kill idle chat tmux session %s: %w", tmuxName, err)
	}
	// Clear-then-kill is two writes, and a wake landing between them re-points
	// the row at a pane this call is about to destroy. WakeChat finds the
	// pointer nil, spawnChatTmux sees the pane still live and returns
	// OutcomeAlreadyLive without spawning anything, and the caller re-persists
	// the name because the row no longer carries it. The kill then lands and
	// leaves a POINTED row over a dead pane — the pair the guard child reads as
	// the agent having exited, which finalizes the session.
	//
	// So reconcile against reality once the pane is actually gone. A name
	// comparison alone cannot do it: the pane name is derived from the repo and
	// chat ids, so a wake that respawned the pane restores the SAME name, and
	// clearing on the name would strand that new, legitimate pane. tmux is the
	// arbiter — clear only a pointer whose pane no longer exists.
	//
	// Best effort by construction: the reap itself succeeded, the pane is down,
	// and the row survives either way. A failure here is logged rather than
	// returned, because reporting the reap as failed would retry a teardown
	// that has already happened.
	if chatNow, getErr := l.agentChats.GetByAgentSessionID(ctx, agentSessionID); getErr != nil {
		l.logger.Warn().Err(getErr).
			Str("agentSessionID", agentSessionID).
			Msg("could not re-read the chat after an idle reap; a concurrent wake may have left a stale pane pointer")
	} else if chatNow != nil && chatNow.TmuxSessionName != nil && *chatNow.TmuxSessionName == tmuxName &&
		!l.tmux.HasSession(ctx, tmuxName) {
		if clearErr := l.agentChats.UpdateTmuxSessionName(ctx, agentSessionID, nil); clearErr != nil {
			l.logger.Error().Err(clearErr).
				Str("agentSessionID", agentSessionID).
				Str("tmuxSession", tmuxName).
				Msg("chat was re-pointed at the reaped pane and the pointer could not be re-cleared")
		} else {
			l.logger.Info().
				Str("agentSessionID", agentSessionID).
				Str("tmuxSession", tmuxName).
				Msg("a concurrent wake re-pointed the chat at the reaped pane; pointer cleared again")
		}
	}

	l.logger.Info().
		Str("session", sessionID).
		Str("agentSessionID", agentSessionID).
		Str("tmuxSession", tmuxName).
		Msg("reaped idle chat tmux session; chat row preserved and re-attachable")
	return nil
}

// agentLogPathFor returns the bossd-owned log path for an agent session
// inside agentLogsDir. Mirrors the per-session naming used elsewhere
// (PluginRunner.logPathFor) so a single tail can follow either a headless
// or interactive run by agent_session_id.
func (l *Lifecycle) agentLogPathFor(agentSessionID string) string {
	return agentLogPathFor(l.agentLogsDir, agentSessionID)
}

func agentLogPathFor(agentLogsDir, agentSessionID string) string {
	return bossalog.AgentLogFile(agentLogsDir, agentSessionID)
}

// startTmuxChat is a thin wrapper around StartTmuxChat that supplies the
// tmux-hosted prompt (the session plan) and the build title.
// All actual lifecycle work — tmux spawn, agent_chats row,
// idempotency, cleanup — lives in StartTmuxChat.
func (l *Lifecycle) startTmuxChat(
	ctx context.Context,
	sessionID string,
	opts StartSessionOpts,
	session *models.Session,
	_ *gitpkg.CreateResult,
) (string, error) {
	title := chatlabel.Title(chatlabel.RoleBuild, "")
	// Select delivery mechanics (command vs paste) from the plan, then set the
	// delivery intent from provenance: an unattended session has no human to
	// press Enter, so its payload must be submitted and verified. The intent is
	// derived from provenance, never guessed from the plan's content.
	//
	// opts is the authoritative provenance signal here: this is the same
	// cron/tmux_unattended routing that steered StartSession into startTmuxChat,
	// and it is reliable even though the caller's `session` snapshot is read
	// before StartSession stamps CronJobID/IsTmuxUnattended onto the row (so
	// isUnattendedSession(session) can still be false on this path). The session
	// predicate is kept as a fallback for any future caller that funnels a
	// fully-populated session through with empty opts.
	input := chatInputMechanicsFromPrompt(session.Plan)
	input.Role = domain.AgentChatRoleBuild
	if opts.CronJobID != "" || opts.IsTmuxUnattended || opts.Detach || isUnattendedSession(session) {
		input.Delivery = DeliverySubmit
		// On the chat, not the session, where a person's later chat inherits it.
		model := FirstRunModel(session.AgentName, session.Plan, session.Model, true)
		input.Model = &model
	}
	// Unattended/cron sessions wire their session-keyed Stop hook earlier in
	// StartSession (opts.HookToken); pass an empty HookOpts so StartTmuxChat
	// doesn't install a duplicate run-keyed entry.
	hookOpts := HookOpts{HeadlessCapabilityProfile: opts.HeadlessCapabilityProfile}
	id, err := l.StartTmuxChat(ctx, sessionID, input, title, hookOpts)
	var unconfirmed *DeliveryUnconfirmedError
	if !errors.As(err, &unconfirmed) || !unconfirmed.relaunchable() {
		return id, err
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < l.tmux.SessionStartReadyDeadline() {
		unconfirmed.Diagnosis.logFields(l.logger.Warn()).Str("session", sessionID).Msg("first input not confirmed; insufficient context budget to relaunch")
		return id, err
	}
	unconfirmed.Diagnosis.logFields(l.logger.Warn()).Str("session", sessionID).Msg("first input not confirmed; relaunching the chat once")
	return l.StartTmuxChat(ctx, sessionID, input, title, hookOpts)
}

// cronAutonomyDirective is appended to the agent's system prompt for every
// chat in a cron-spawned session. It tells the agent it is running unattended
// so it stops asking questions a human will never answer — the failure mode
// that previously stranded cron runs at a "? question" prompt. bossd still
// opens and tags the PR after the run stops, so the agent only needs to
// complete its task and commit.
const cronAutonomyDirective = "You are running as an autonomous, scheduled (cron) job. " +
	"The environment variable BOSS_CRON=true is set. No human is watching this run and " +
	"no one will ever answer a question, approve a plan, or confirm an action. " +
	"Make every decision yourself: if you would normally pause to ask, pick the most " +
	"reasonable option and proceed. Never block waiting for input. " +
	"Complete your task and commit your work — the system opens and tags the pull request " +
	"for you after you stop."

// zeroOutputAutonomyDirective replaces cronAutonomyDirective for every
// unattended zero-output session — a zero-output cron job or a zero-output
// trigger launch (BOS-1477). Such a session runs in the user's repository
// checkout, so the cron directive's "commit your work" would be destructive
// there.
const zeroOutputAutonomyDirective = "You are running as an autonomous zero-output run. " +
	"There is no worktree and no pull request for this run. Do not commit or modify repository files. " +
	"No human is watching, so make decisions yourself and never wait for input."

// unattendedSubagentDirective is appended to every unattended session's prompt,
// right after whichever autonomy directive above was selected. Unattended runs
// execute skills — boss-build, boss-repair, boss-plan, the bs-sweep-* family —
// whose protocols mandate awaited subagent dispatch (a multi-lens review stack,
// a per-strategy repair pass). Yet the only autonomy instruction bossd injected
// before this constant, cronAutonomyDirective, is silent on subagents: it is
// entirely about not waiting for a human. An agent reading a prompt that spells
// out one autonomy grant and omits another reasonably reads the omission as a
// boundary, and at least one build session did exactly that — it skipped its
// mandated review stack, reviewed inline and single-voice, and shipped defects
// that the multi-lens stack exists to catch.
//
// This is deliberately an INSTRUCTION-layer fix and NOT skill-frontmatter
// `allowed-tools` / `disallowed-tools`. Those fields are permission-layer
// PRE-AUTHORISATION ("tools usable without asking permission"), and the
// permission layer is not where this gap lives. Where the operator has enabled
// bossd-plugin-claude's `dangerously_skip_permissions` setting (opt-in, default
// "false" — see that plugin's UserSettings and BuildInteractiveCommand, which
// appends --dangerously-skip-permissions only when the toggle is on), the layer
// is already fully open, so `allowed-tools` would be a no-op and
// `disallowed-tools` could only restrict further. Where the toggle is off, the
// session prompts for permission and no frontmatter field bossd could set would
// pre-authorise it either. Neither configuration is fixed by `allowed-tools`;
// what is missing in both is a statement of the authority, so the fix belongs in
// the instruction channel bossd already owns. Do not retry either field.
//
// Residual failure mode, deliberately not papered over here: with the toggle
// off, an unattended session that acts on this directive can still block on a
// permission prompt with no human to answer it. That is a permission-layer
// operator setting, out of scope for this constant.
//
// The grant is bounded to what the running skill already mandates, with
// awaited-dispatch behaviour defined by the consumer step rather than by
// foreground execution: a dispatch mechanism that backgrounds every dispatch is
// not a violation; fire-and-forget is. It is prose, not a mechanism: it makes
// the authority explicit and greppable, and cannot guarantee any model honours
// it.
//
// The escalation keys on UNDONE WORK, not on a failed dispatch call. Every skill
// that mandates dispatch also documents an inline fallback for when the dispatch
// tool itself errors, and treats that fallback as non-fatal (boss-repair's
// Strategy A/B/C dispatch, boss-build Step 6b/6c's `references/review-stack.md`
// run, boss-finalize's inline Steps 1-8). Because this directive outranks a
// skill body, an escalation worded as "cannot dispatch" would override those
// fallbacks and let a transient tool error abandon a repair, review, or
// finalize the orchestrator was fully capable of completing itself — turning a
// recoverable hiccup into a non-clean terminal state. So the non-clean route is
// reserved for the case the fallbacks cannot cover: the mandated work actually
// went undone. Do not re-word this to fire on dispatch failure itself.
const unattendedSubagentDirective = "Launching this boss-managed unattended session IS the operator's " +
	"standing request for the subagent dispatches your running skill's protocol mandates. You are " +
	"authorised to dispatch them without asking, and skipping them is not the conservative choice — " +
	"it silently downgrades the work you were launched to do. Bound that grant to the protocol: " +
	"dispatch only what it mandates. If your dispatch tool backgrounds every dispatch, that is not " +
	"a violation of this grant; fire-and-forget is. Do not proceed past the step that consumes a " +
	"dispatch's result without that result in hand, do not assume or fabricate a pending dispatch's " +
	"outcome, and do not tear down a dispatch's workspace before its stated budget elapses. This " +
	"bound authorises mandated dispatches rather than open-ended fan-out or convenience delegation. " +
	"If a dispatch you cannot make has a documented " +
	"inline fallback, take that fallback: it is the protocol's own recovery, and completing the " +
	"mandated work inline is a clean result, not a downgrade. Escalate only when the mandated work " +
	"itself goes undone — the protocol documents no fallback, or the fallback also failed: then do " +
	"not report a clean result, state it verbatim as SUBAGENT-DISPATCH-UNAVAILABLE, name the " +
	"mandated work left undone, and route the run to its non-clean terminal state."

// attendedSubagentDirective is the attended-chat sibling of the constant above,
// appended to a boss-managed chat that has a human in it unless the operator set
// `subagent_dispatch_grant` to "unattended" (BOS-882).
//
// It exists for the same reason and at the same layer. Read the block comment on
// unattendedSubagentDirective first: the instruction-layer-not-permission-layer
// reasoning, and the escalation keying on UNDONE WORK rather than on a failed
// dispatch call, apply here word for word and are not restated. What follows is
// only what is different about the attended case.
//
// WHY ATTENDED CHATS NEEDED THEIR OWN CONSTANT. The unattended directive rests
// its authority on the act of launching: an operator who starts an unattended
// run is not present to be asked, so the launch itself is the standing request.
// That claim is simply false in a chat with a human in it, and re-using the
// wording would put a false sentence in a system prompt. So the attended grant
// rests on the two things that are actually true: bossanova ships this grant on
// by default, and no opt-out is in effect for this chat through the named,
// persisted, reversible setting that exists to withdraw it.
//
// The wording is "no opt-out is IN EFFECT", never "the operator has not opted
// out", and the difference is load bearing rather than stylistic. The resolver
// fails open (config.ResolveSubagentDispatchGrant), so an operator who mistypes
// the opt-out — or whose settings.json cannot be read — reaches this branch
// having tried to withdraw the grant. "They have not opted out" is then a
// sentence the daemon cannot back, and asserting an operator's configuration
// back to the model on the one path where bossanova got it wrong is the exact
// dishonesty this constant is otherwise careful to avoid. "No opt-out is in
// effect" is true on every path that reaches here, because it describes
// bossanova's resolved state rather than the operator's intent.
// ResolveSubagentGrantForSpawn warns whenever the two diverge.
//
// The directive says so explicitly, and says
// explicitly that this is NOT the user speaking in this chat — it must never be
// re-worded to narrate a bossanova default as the user's own standing
// instruction. That honesty is a tested property, not a stylistic preference.
//
// WHY THE DEFAULT FLIPPED. Attended chats were previously excluded on a
// no-surprise-fan-out rationale, which turned out to buy nothing: nearly every
// boss skill's protocol mandates awaited dispatch (boss-plan's drafting and
// extension reviewers, boss-review's finders and verifiers, boss-repair
// Phase 2, boss-epic's child fan-out), so the exclusion did not prevent fan-out
// — it silently collapsed protocol-mandated work into the parent context while
// the skill could still report a clean run. Where a skill promotes confidence on
// multi-reviewer agreement, that collapse also makes the agreement signal untrue.
// The bound, not the exclusion, is what prevents surprise, so the bound is
// carried over verbatim in substance: only what the protocol mandates, every
// awaited-dispatch behaviour defined by the consumer step rather than by
// foreground execution, documented inline fallbacks still a clean result,
// escalation reserved for mandated work that actually goes undone.
//
// The one clause with no unattended counterpart is the reminder that a human IS
// present, so anything beyond the mandated dispatches remains theirs to ask for.
// That is the sentence keeping this a narrow grant rather than a licence to
// delegate for convenience, and it is the first thing a widening edit would
// drop. The operator's escape hatch is `subagent_dispatch_grant: "unattended"`,
// which withdraws this directive and restores the previous attended behaviour.
const attendedSubagentDirective = "Bossanova ships the subagent-dispatch grant enabled for attended " +
	"boss-managed chats by default, and no operator opt-out is in effect for this chat (the " +
	"`subagent_dispatch_grant` key in bossanova's settings.json, set to \"unattended\" to withdraw the " +
	"grant). That shipped default " +
	"and that operator setting are what authorise the subagent dispatches your running skill's protocol " +
	"mandates — not anything the user has asked for in this chat. You are authorised to dispatch them without " +
	"asking, and skipping them is not the conservative choice — it silently downgrades the work the skill was " +
	"invoked to do. Bound that grant to the protocol: dispatch only what it mandates, and always await every " +
	"dispatch. If your dispatch tool backgrounds every dispatch, that is not a violation of this grant; " +
	"fire-and-forget is. Do not proceed past the step that consumes a dispatch's result without that result " +
	"in hand, do not assume or fabricate a pending dispatch's outcome, and do not tear down a dispatch's " +
	"workspace before its stated budget elapses. This bound authorises mandated dispatches rather than " +
	"open-ended fan-out or convenience delegation. A human is present " +
	"in this chat, so anything beyond the protocol's mandated dispatches is still theirs to ask for. If a " +
	"dispatch you cannot make has a documented inline fallback, take that fallback: it is the protocol's own " +
	"recovery, and completing the mandated work inline is a clean result, not a downgrade. Escalate only when " +
	"the mandated work itself goes undone — the protocol documents no fallback, or the fallback also failed: " +
	"then do not report a clean result, state it verbatim as SUBAGENT-DISPATCH-UNAVAILABLE, name the mandated " +
	"work left undone, and tell the operator what is missing before continuing."

// isCronSession reports whether the session was spawned by the cron scheduler.
func isCronSession(sess *models.Session) bool {
	return sess != nil && sess.CronJobID != nil && *sess.CronJobID != ""
}

// isUnattendedSession reports whether a session runs autonomously with no human
// in the loop — a scheduled cron job, a tmux_unattended session (e.g. /boss-epic),
// OR a durable tmux-hosted `boss new --detach` run (Detach). Cron-job scheduler
// bookkeeping stays keyed on CronJobID; this predicate governs autonomy: env
// (BOSS_CRON), the autonomy directive, headless-finalize exclusion, completion-gate
// eligibility, and the restart orphan-sweep exclusion. Detach joins the class so a
// tmux-hosted detach run's finalize Stop hook is admitted by the completion gate
// and it is never swept to Orphaned; a fallback (paneless) detach run leaves Detach
// false and stays in the headless class.
func isUnattendedSession(sess *models.Session) bool {
	return isCronSession(sess) || (sess != nil && (sess.IsTmuxUnattended || sess.Detach))
}

// unattendedMarkerEnv is the env every unattended run carries, whichever path
// launched it. BOSS_UNATTENDED is the name that says what it means: no human is
// watching, so skills take their headless branch. BOSS_CRON is the legacy
// spelling every published skill already reads, so it stays set alongside —
// despite its name it never implied a scheduled job (BOSS_CRON_JOB_ID does).
func unattendedMarkerEnv() map[string]string {
	return map[string]string{
		"BOSS_UNATTENDED": "true",
		"BOSS_CRON":       "true",
	}
}

// managedSessionEnv returns BOSS_* context, omitting unresolved binaries.
// Unattended markers match BuildAppendSystemPrompt; cron identity is cron-only.
// Autonomous spawns share launch facts without changing the parent lifecycle.
func managedSessionEnv(f Facts) map[string]string {
	env := map[string]string{
		"BOSS_SESSION_ID":       f.SessionID,
		"BOSS_AGENT_SESSION_ID": f.AgentSessionID,
		"BOSS_REPO_ID":          f.RepoID,
		"BOSS_AGENT":            f.Agent,
		"BOSS_WORKTREE":         f.Worktree,
		"BOSS_SETTINGS_PATH":    f.SettingsPath,
		"BOSS_SOCKET":           f.Socket,
	}
	if f.BossBin != "" {
		env["BOSS_BIN"] = f.BossBin
	}
	if f.ReviewAppURL != "" {
		env[ReviewAppURLEnv] = f.ReviewAppURL
	}
	if f.McpBin != "" {
		env["BOSS_MCP_BIN"] = f.McpBin
	}
	if f.IsUnattended {
		for k, v := range unattendedMarkerEnv() {
			env[k] = v
		}
	}
	if f.IsCron {
		env["BOSS_CRON_JOB_ID"] = f.CronJobID
		env["BOSS_CRON_NAME"] = f.CronName
		env[verifyjob.QuotaFloorEnv] = f.QuotaFloor
	}
	if f.IsUnattended && f.IsQuickChat {
		env[zeroOutputEnvKey] = "true"
	}
	return env
}

// zeroOutputEnvKey marks an unattended zero-output run: it works in the
// repository checkout itself, so it has no worktree, branch or PR to finalize,
// and a run that has finished may end its own session with `boss archive`
// (ArchiveSession finalizes such a session rather than archiving it).
const zeroOutputEnvKey = "BOSS_ZERO_OUTPUT"

// Facts is the single resolved view of a managed chat's environment,
// shared by ManagedSessionEnv (env vars) and bossSessionContext (system
// prompt) so the two can never disagree. All filesystem/config resolution
// happens here; the builders that consume it are pure.
type Facts struct {
	SessionID      string
	AgentSessionID string
	RepoID         string
	Agent          string
	Worktree       string
	SettingsPath   string
	Socket         string
	BossBin        string // "" when neither a trusted boss binary nor a repo-local <worktree>/bin/boss resolved
	McpBin         string // "" when no trusted mcp binary was resolved
	ReviewAppURL   string // the daemon's ReviewAppURLEnv; "" when it serves no review app
	RepoTrusted    bool
	IsCron         bool
	IsQuickChat    bool
	IsUnattended   bool
	CronJobID      string
	CronName       string
	QuotaFloor     string // cron only: verifyjob.QuotaFloorValue of the job prompt (the session plan)
}

func resolveChatLaunchFacts(sess *models.Session, agentSessionID, agentName string, autonomous bool, repo *models.Repo) Facts {
	f := ResolveSessionFacts(sess, agentSessionID, agentName, repo)
	f.IsUnattended = f.IsUnattended || autonomous
	return f
}

// ResolveSessionFacts gathers chat context and paths. McpBin is trusted-only;
// BossBin prefers a trusted binary, then a repo-local fallback for trusted repos.
// Missing values remain empty so callers degrade gracefully.
//
// agentName overrides sess.AgentName for this chat in both env and prompt;
// pass "" to retain the session agent.
func ResolveSessionFacts(sess *models.Session, agentSessionID, agentName string, repo *models.Repo) Facts {
	f := Facts{AgentSessionID: agentSessionID, RepoTrusted: repotrust.Allowed(repo)}
	if sess != nil {
		f.SessionID = sess.ID
		f.RepoID = sess.RepoID
		f.Worktree = sess.WorktreePath
		f.IsQuickChat = sess.IsQuickChat
		f.IsUnattended = isUnattendedSession(sess)
		if isCronSession(sess) {
			f.IsCron = true
			f.CronJobID = *sess.CronJobID
			f.CronName = sess.Title
			f.QuotaFloor = verifyjob.QuotaFloorValue(&domain.CronJob{Prompt: sess.Plan})
		}
	}
	f.Agent = agentName
	if f.Agent == "" && sess != nil {
		f.Agent = sess.AgentName
	}
	if p, err := config.Path(); err == nil {
		f.SettingsPath = p
	}
	if s, err := config.Load(); err == nil {
		if sock, ok, err := config.ConfiguredSocketPath(s); err == nil && ok {
			f.Socket = sock
		}
	}
	if f.Socket == "" {
		if dir, err := config.DefaultAppDataDir(); err == nil {
			f.Socket = filepath.Join(dir, "bossd.sock")
		}
	}
	f.BossBin = config.ResolveTrustedExecutable("boss")
	if f.BossBin == "" && f.RepoTrusted {
		f.BossBin = resolveRepoLocalBoss(f.Worktree)
	}
	f.McpBin = config.ResolveMcpBinary()
	f.ReviewAppURL = os.Getenv(ReviewAppURLEnv)
	return f
}

// resolveRepoLocalBoss returns an executable regular <worktree>/bin/boss, else "".
// Callers must first establish repository trust: a branch can commit this binary,
// so its presence alone is not evidence that the operator trusts it.
func resolveRepoLocalBoss(worktree string) string {
	if worktree == "" {
		return ""
	}
	candidate := filepath.Join(worktree, "bin", "boss")
	info, err := os.Stat(candidate)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
		return ""
	}
	return candidate
}

// bossSessionContext describes the chat's own bossanova identifiers and how to
// act on them, built purely from resolved facts. It enumerates NO tools (the
// previous hand-listed subset caused agents to wrongly conclude a capability
// was absent). It points the agent at `boss env` — the self-describing context
// + CLI/MCP capability inventory command — with `boss --help` as a fallback,
// and hard-forbids working around a missing capability by editing boss state
// directly.
func bossSessionContext(f Facts) string {
	var bossRef, helpRef, renameRef, chatRenameRef string
	if f.BossBin != "" {
		bossRef = "the boss CLI at " + f.BossBin
		helpRef = "`" + f.BossBin + " env` (or `" + f.BossBin + " --help`)"
		renameRef = "`" + f.BossBin + " rename " + f.SessionID + " <new title>`"
		chatRenameRef = "`" + f.BossBin + " chat rename " + f.AgentSessionID + " <new title>`"
	} else if f.RepoTrusted {
		// BOS-230: no boss CLI resolved (not trusted, no repo build). Tell the
		// truth and point at the build recipe instead of advertising `boss` as
		// if it were on PATH — the honest half of the fix.
		bossRef = "the boss CLI (not available in this environment — build it with `make build`, then use `./bin/boss`)"
		helpRef = "`./bin/boss env` (or `./bin/boss --help`)"
		renameRef = "`./bin/boss rename " + f.SessionID + " <new title>`"
		chatRenameRef = "`./bin/boss chat rename " + f.AgentSessionID + " <new title>`"
	} else {
		bossRef = "the trusted boss CLI (not available in this environment; do not run a binary from the worktree)"
		helpRef = "the available boss MCP tools or a trusted boss CLI installed outside the worktree"
		renameRef = "the documented session rename operation"
		chatRenameRef = "the documented chat rename operation"
	}
	// Advertise exactly the identifier vars managedSessionEnv exports, so the
	// prompt never names an unset var (BOS-230). BOSS_BIN and BOSS_MCP_BIN are
	// listed only when their binary resolved — the same condition managedSessionEnv
	// gates their export on. This list is a parallel copy of that gating, kept
	// honest by TestBossSessionContext_AdvertisesExactlyExportedIdentifiers, which
	// fails if a future export drifts from the advertised set.
	idVars := []string{
		"BOSS_SESSION_ID", "BOSS_AGENT_SESSION_ID", "BOSS_REPO_ID", "BOSS_AGENT",
		"BOSS_WORKTREE", "BOSS_SETTINGS_PATH", "BOSS_SOCKET",
	}
	if f.BossBin != "" {
		idVars = append(idVars, "BOSS_BIN")
	}
	if f.McpBin != "" {
		idVars = append(idVars, "BOSS_MCP_BIN")
	}
	prompt := "You are running inside a bossanova-managed chat. Your boss identifiers are: " +
		"session ID " + f.SessionID + ", agent-session (chat) ID " + f.AgentSessionID + ", " +
		"repository ID " + f.RepoID + ", agent " + f.Agent + ", worktree " + f.Worktree + ". " +
		"These, plus the daemon socket and binary paths, are also in your environment as " +
		strings.Join(idVars, ", ") + " (context for you, not an " +
		"action surface). To act on this session or chat, use " + bossRef + " — run " + helpRef +
		" for your live session context plus the full, current CLI command and MCP tool inventory " +
		"(for example, " + chatRenameRef + " retitles this chat, while " + renameRef +
		" retitles the whole session and its pull request). " +
		"Boss operations are keyed on the session ID and agent-session (chat) ID above. " +
		"Do not assume a capability is missing without checking " + helpRef + " first. " +
		"Never edit the boss database or session files directly, and never invent a workaround " +
		"for a missing capability. If no documented boss command covers what you need, stop and " +
		"report that you are blocked."
	// No mcp__boss__* claim. bossd does not configure MCP servers for a chat —
	// each harness discovers them natively and the repo declares them — so it
	// cannot know whether this chat has the boss server, and a prompt that
	// asserted it would be advertising tools the agent may not have. BOSS_MCP_BIN
	// above is a different thing: it is an env export that still happens, and the
	// idVars list must keep mirroring managedSessionEnv exactly.
	if warning := installedSkillDriftWarning(f); warning != "" {
		prompt += " " + warning
	}
	return prompt
}

// installedSkillDriftWarning returns the source-drift warning for a session's
// worktree. Every probe is best-effort: skill freshness must not block chat
// launch in consuming repositories or on a broken local filesystem.
func installedSkillDriftWarning(f Facts) string {
	if f.Worktree == "" {
		return ""
	}
	srcRoot, found := libskillinstall.FindSourceRoot(f.Worktree)
	if !found {
		return ""
	}
	agent := libskillinstall.AgentClaude
	if a := libskillinstall.Agent(f.Agent); a == libskillinstall.AgentCodex || a == libskillinstall.AgentAntigravity {
		agent = a
	}
	dir, err := libskillinstall.DirForAgent(agent)
	if err != nil {
		return ""
	}
	drift, err := libskillinstall.SourceDrift(dir, srcRoot)
	if err != nil || !drift {
		return ""
	}
	return "Warning: the boss skill files installed at " + dir + " do not match this repository's skill sources at " + filepath.Join(srcRoot, "skills") + " — the installed skill bodies may be out of date. Prefer the repo copies under " + libskillinstall.SourceRelPath + "/skills/ when a skill body and the repo disagree, and report the drift."
}

// ResolveSubagentGrantForSpawn resolves the operator's subagent-dispatch mode
// for one chat spawn and reports, at Warn, any configured value bossd had to
// DISCARD — a settings file it could not read, or a value that is not a
// recognised mode (in practice, a typo of the "unattended" opt-out).
//
// The resolver fails open on both (config.ResolveSubagentDispatchGrant), which
// is the right default: a typo must not silently degrade every attended chat,
// and it must not fail daemon startup. But failing open silently means the one
// operator who tried to withdraw the grant is the one operator who is told
// nothing — and the attended directive then states that they have not opted
// out, which their own settings.json contradicts. This is the signal that makes
// the fail-open recoverable.
//
// It is the single place that warning is shaped, for the same reason
// LogUndeliveredInstructions is: every spawn site should report identically.
// The logging lives here rather than in config because config is linked into
// the boss TUI, where zerolog's default stderr writer corrupts the Bubble Tea
// display; bossd's logger is file-backed.
func ResolveSubagentGrantForSpawn(logger zerolog.Logger) config.SubagentDispatchGrant {
	grant, discarded := config.LoadSubagentDispatchGrant()
	if discarded != "" {
		logger.Warn().
			Str("resolved", string(grant)).
			Str("reason", discarded).
			Msg("discarded the configured subagent dispatch grant")
	}
	return grant
}

// BuildAppendSystemPrompt returns the per-chat system-prompt suffix bossd injects
// into every agent launch — the boss session context for every chat, plus the
// autonomy directive for unattended sessions (cron OR tmux_unattended) — plus
// the names of the instruction classes it carries, so a spawn site can say what
// was dropped when the runner declares it never carried the suffix into argv
// (see LogUndeliveredInstructions). The classes are derived in the same branches
// that append the text, so the two cannot drift: classes is nil exactly when the
// text is empty.
//
// The class names are deliberately coarse — they name what kind of instruction
// was lost, never its contents, so the report can be logged without leaking the
// prompt body.
//
// grant is the operator's ALREADY-RESOLVED subagent-dispatch mode
// (config.ResolveSubagentDispatchGrant). It is passed in rather than loaded
// here so the grant matrix is testable without a settings file on disk, and so
// the discard warning has exactly one emitter per spawn
// (ResolveSubagentGrantForSpawn) rather than firing from inside composition.
//
// That is NOT a purity claim, and it should not be restated as one:
// ResolveSessionFacts below reads settings itself for the socket path, so a
// spawn already performs two independent settings reads that are not
// snapshotted together. That predates this parameter and is unrelated to the
// grant — but do not add a third read here on the strength of a purity this
// function does not have.
//
// Callers that have no settings to consult can pass the zero value: it never
// reaches config.ResolveSubagentDispatchGrant, it simply is not the opt-out, so
// the branch below keeps the shipped default.
func BuildAppendSystemPrompt(sess *models.Session, agentSessionID, agentName string, grant config.SubagentDispatchGrant, repo *models.Repo) (string, []string) {
	if sess == nil {
		return "", nil
	}
	return buildAppendSystemPromptFromFacts(ResolveSessionFacts(sess, agentSessionID, agentName, repo), grant)
}

func buildAppendSystemPromptFromFacts(f Facts, grant config.SubagentDispatchGrant) (string, []string) {
	prompt := bossSessionContext(f)
	classes := []string{InstructionClassSessionContext}
	if f.IsUnattended {
		// IsQuickChat inside the unattended branch is the zero-output session
		// marker (StartSessionOpts.ZeroOutput sets it) for cron and trigger
		// launches alike; keying on IsCron here would hand a trigger's
		// zero-output run the cron directive and its "commit your work".
		if f.IsQuickChat {
			prompt += "\n\n" + zeroOutputAutonomyDirective
		} else {
			prompt += "\n\n" + cronAutonomyDirective
		}
		// Both unattended shapes (worktree and zero-output) get the subagent
		// grant, in every configuration: the operator opt-out below is scoped
		// to attended chats and never withdraws an unattended run's authority.
		// The grant is reported under the autonomy class rather than as its own
		// so this branch's class list stays exactly what it has always been.
		prompt += "\n\n" + unattendedSubagentDirective
		classes = append(classes, InstructionClassAutonomyDirective)
	} else if grant != config.SubagentDispatchGrantUnattended {
		// Attended chats get the grant by default (BOS-882). The comparison is
		// against the opt-out, not for the default, so every other value —
		// including the zero value from a caller with no settings to consult —
		// keeps the shipped grant rather than silently withdrawing it.
		prompt += "\n\n" + attendedSubagentDirective
		classes = append(classes, InstructionClassSubagentGrant)
	}
	return prompt, classes
}

// killTmuxChatBestEffort tears down a tmux session created during a failed
// StartTmuxChat. Errors are logged but never returned — the caller is
// already on a failure path and the surfaced error wraps the original
// cause.
//
// Why it is detached: the failure being cleaned up is frequently the caller's
// context expiring — the switch route reaches StartTmuxChat under the switch's
// respawn budget, and a readiness wait that spends it fails exactly that way —
// so on the caller's context the kill fails immediately, leaking precisely the
// pane this exists to reclaim. A leaked pane whose agent process is still
// running lasts the host's lifetime. Panes spawned through the server-side chat
// spawner additionally arm RemainOnExit (spawn_chat_tmux.go) and so outlive even
// their process exiting; StartTmuxChat's own spawn above does NOT, which is why
// an exit on this path collapses the session and leaves capture-pane failing.
func (l *Lifecycle) killTmuxChatBestEffort(ctx context.Context, sessionID, agentSessionID, tmuxName string) {
	if l.tmux == nil {
		return
	}
	detach.Cleanup(ctx, detach.CleanupBudget, func(killCtx context.Context) {
		if err := l.tmux.KillSession(killCtx, tmuxName); err != nil {
			l.logger.Warn().Err(err).
				Str("session", sessionID).
				Str("agentSessionID", agentSessionID).
				Str("tmuxSession", tmuxName).
				Msg("failed to kill tmux session during failure cleanup")
		}
	})
}
