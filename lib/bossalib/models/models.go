// Package models defines Go types and wire vocabularies shared across modules.
// Daemon-local entities belong to bossd/internal/domain.
package models

import (
	"time"

	"github.com/recurser/bossalib/machine"
)

// MergeStrategy represents the merge method used when auto-merging PRs.
// Default is MergeStrategyMerge, matching GitHub's default.
type MergeStrategy string

const (
	MergeStrategyMerge  MergeStrategy = "merge"
	MergeStrategyRebase MergeStrategy = "rebase"
	MergeStrategySquash MergeStrategy = "squash"
)

// Valid reports whether m is one of the recognized merge strategies
// (merge/rebase/squash). The empty string and any unknown value are invalid.
func (m MergeStrategy) Valid() bool {
	switch m {
	case MergeStrategyMerge, MergeStrategyRebase, MergeStrategySquash:
		return true
	default:
		return false
	}
}

// MergeStrategies returns the recognized merge strategies in canonical cycle
// order (merge, rebase, squash). It is the single source of truth for the
// allowed values — the TUI cycler and any picker should source from here rather
// than duplicating bare string literals.
func MergeStrategies() []MergeStrategy {
	return []MergeStrategy{MergeStrategyMerge, MergeStrategyRebase, MergeStrategySquash}
}

// ParseMergeStrategy normalizes a stored/wire string into a validated
// MergeStrategy. A valid value maps to itself; the empty string and any unknown
// value map to the default MergeStrategyMerge (matching the DB column default
// 'merge'). This replaces unchecked MergeStrategy(s) casts at storage
// boundaries.
func ParseMergeStrategy(s string) MergeStrategy {
	m := MergeStrategy(s)
	if m.Valid() {
		return m
	}
	return MergeStrategyMerge
}

// Repo represents a registered Git repository.
type Repo struct {
	ID                     string
	DisplayName            string
	LocalPath              string
	OriginURL              string
	DefaultBaseBranch      string
	WorktreeBaseDir        string
	SetupScript            *string
	ServeScript            *string
	CanAutoMerge           bool
	CanAutoMergeDependabot bool
	CanAutoRepair          bool
	CanAutoRotate          bool
	// ShouldArchiveSessionsAfterMerge controls whether the daemon archives a session
	// once its PR is detected as merged. Defaults true.
	ShouldArchiveSessionsAfterMerge bool
	// ShouldArchiveSessionsAfterPRClose archives a session 24 hours after its
	// pull request closed without merging. ShouldArchiveIdleSessions archives a
	// session with no pull request after 7 idle days. Both default on for a
	// repository added after the upgrade that introduced them, off before.
	ShouldArchiveSessionsAfterPRClose bool
	ShouldArchiveIdleSessions         bool
	// ShouldCopyEnvFiles copies the checkout's .env files that are not in git
	// into each new session's worktree. Defaults false.
	ShouldCopyEnvFiles bool
	// ShouldStackSameCode stacks an unattended session on an older one that
	// changes the same function, by itself. Defaults true.
	ShouldStackSameCode bool
	// LookAfterPRs is how pull requests that no session made are looked after.
	LookAfterPRs LookAfterPRs
	// CanAutoDeleteBranches controls whether the daemon deletes a session's git
	// branch once its session is archived. Defaults true.
	CanAutoDeleteBranches bool
	// ShouldKeepBranchesCurrent controls whether the daemon proactively rebases the
	// repo's other in-flight session branches onto the base branch whenever a
	// merge advances it, force-pushing with lease (BOS-521). Opt-in — every
	// rebase re-runs CI — so it defaults false.
	ShouldKeepBranchesCurrent bool
	MergeStrategy             MergeStrategy
	LinearAPIKey              string
	SentryAPIKey              string
	SentryOrg                 string
	// TrackerKeys are the stored named tracker keys, by the environment variable
	// each is handed to sessions and gates in. The values are secrets.
	TrackerKeys map[string]string
	// DefaultSubagentPool names the vendor pool new sessions of this repo send
	// their no-model subagents to when the request does not choose one; empty
	// means no default (Anthropic never needs one, so it is never stored).
	DefaultSubagentPool string
	// IsTrusted records that the local user trusts this repo's own
	// configuration: only a trusted repo's agents get Codex project trust and
	// the global proof secrets (BOS-1562). Set locally only — the orchestrator
	// stream cannot change it. New repos default untrusted.
	IsTrusted bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// AutoArchiveReason names the automatic rule that archived a session.
type AutoArchiveReason string

// The stored values of AutoArchiveReason.
const (
	AutoArchiveReasonNone     AutoArchiveReason = ""
	AutoArchiveReasonPRClosed AutoArchiveReason = "pr_closed"
	AutoArchiveReasonIdle     AutoArchiveReason = "idle"
)

// AutoArchiveHold names what stopped an automatic archive.
type AutoArchiveHold string

// The stored values of AutoArchiveHold.
const (
	AutoArchiveHoldNone               AutoArchiveHold = ""
	AutoArchiveHoldUncommittedChanges AutoArchiveHold = "uncommitted_changes"
	AutoArchiveHoldUnpushedCommits    AutoArchiveHold = "unpushed_commits"
	AutoArchiveHoldLocalFiles         AutoArchiveHold = "local_files"
	AutoArchiveHoldWorktreeState      AutoArchiveHold = "worktree_state"
	AutoArchiveHoldCheckFailed        AutoArchiveHold = "check_failed"
)

// Session represents an agent coding session.
type Session struct {
	ID                      string
	RepoID                  string
	Title                   string
	Plan                    string
	WorktreePath            string
	WorktreeCreatedAt       *time.Time
	IsBranchCreated         bool
	BranchName              string
	BaseBranch              string
	State                   machine.State
	AgentSessionID          *string
	AgentName               string
	Model                   string // opaque agent model id; "" = plugin default.
	EffectiveModel          string
	EffectiveEffort         string
	PRReadiedAt             *time.Time
	PRNumber                *int
	PRURL                   *string
	TrackerID               *string
	TrackerRank             *TrackerRank
	TrackerURL              *string
	TmuxSessionName         *string
	LastCheckState          machine.CheckState
	LastCheckStateHeadSHA   *string
	LastCheckStateAt        *time.Time
	StateEnteredAt          *time.Time
	LastObservedReviewState int
	IsAutomationEnabled     bool
	IsVerifyOnly            bool
	// PolicyRef is the origin branch a verify-only session judges with as
	// trial verify policy; empty for every other session.
	PolicyRef string
	// IsOpenedOutside says the daemon picked up this session's pull request by
	// itself: it was opened without a session.
	IsOpenedOutside bool
	// HasOwnClone says WorktreePath is a clone of its own, not a worktree of the
	// repository's checkout, whose branches belong to the person.
	HasOwnClone bool
	// ReviewedHeadSHA is the commit the last automatic review was started for.
	ReviewedHeadSHA string
	// BuilderAgentSessionID is the chat, of another session, that opened the pull
	// request of a session with IsOpenedOutside; empty when none here did.
	BuilderAgentSessionID string
	AttemptCount          int
	BlockedReason         *string

	// LastAttemptHeadSHA is the PR head commit SHA at which the last fix-loop
	// attempt was counted. The dispatcher only consumes a new attempt when the
	// current head SHA differs from this value (a real fix pushed a new commit);
	// a settle lap at an unchanged SHA is free. Reset to nil when the PR goes
	// green (ChecksPassed) or the session is auto-unblocked, so a genuinely new
	// failure starts from a clean slate (BOS-235). Distinct from
	// LastRepairHeadSHA (the repair plugin's cooldown lane).
	LastAttemptHeadSHA *string

	// RotationAttemptCount tracks how many account rotations have been
	// consumed by this headless run (mirrors AttemptCount's per-run tally).
	RotationAttemptCount int
	// RotationResumeAt is the wall-clock time at which a parked (rotation
	// cooldown) session should be resumed. Nil means the session is not
	// currently parked awaiting rotation.
	RotationResumeAt *time.Time

	ArchivedAt *time.Time
	// ResurrectedAt records when the user restored this session. Set by a
	// restore (un-archive or cancelling a deferred archive) and cleared by any
	// landed archive so merge-driven archive paths keep restored sessions live.
	ResurrectedAt *time.Time
	// AutoArchiveReason says which automatic rule archived the session. It is
	// empty for a session that is live or was archived any other way.
	AutoArchiveReason AutoArchiveReason
	// AutoArchiveHold says why an automatic archive last left the session
	// alone; empty when none has.
	AutoArchiveHold AutoArchiveHold
	// IsRemovalHeld says an unattended removal, not an archive rule, set
	// AutoArchiveHold (BOS-3091).
	IsRemovalHeld bool
	// LastActiveAt, PersonRepliedAt, ReplyTrackingStartedAt and IsAwaitingAnswer
	// are the automatic archive rules' own bookkeeping: when the session last
	// printed or worked, when a person last typed into it, since when replies
	// have been recorded at all, and whether its last observed state was a
	// question to the person.
	LastActiveAt           *time.Time
	PersonRepliedAt        *time.Time
	ReplyTrackingStartedAt *time.Time
	IsAwaitingAnswer       bool
	CronJobID              *string
	HookToken              *string
	// AccountID binds the session to a rotation account; nil/empty = the
	// system-default account 0 (no injected env, D9).
	AccountID *string
	// SubagentPool, SubagentAccountID and SubagentModel bind the session's
	// no-model subagents to a pool other than the main agent's; see
	// SubagentBinding. Empty SubagentPool = the same pool as the main agent.
	SubagentPool      string
	SubagentAccountID *string
	SubagentModel     string
	IsTmuxUnattended  bool
	// Detach = this session's initial run is a durable, tmux-hosted --detach
	// autonomous pass; drives unattended-class recovery. False for a detach run
	// that fell back to the paneless headless path.
	Detach bool
	// IsQuickChat marks a session created via `create_session {quick_chat: true}`
	// or `boss new --quick-chat`: a visible, no-worktree/branch/PR chat (planning,
	// recon, plan-review). Such sessions have no implementation output by design,
	// so finalize must not surface their expected no-change result as a failed
	// implementation run (BOS-322). Real quick chats skip finalize entirely; this
	// persisted flag is the defensive backstop for any path that reaches
	// FinalizeSession.
	//
	// IsQuickChat is the SESSION-LEVEL realization of the concept whose
	// JOB-LEVEL declaration is CronJob.IsZeroOutput / StartSessionOpts.ZeroOutput
	// — two layers of one concept, not two spellings of it, so do not converge
	// them and do not add a third. ZeroOutput is a persisted cron_jobs column
	// meaning "run StartSession, but skip its repo-mutating steps"; IsQuickChat
	// is this per-session fact (sessions.is_quick_chat) meaning "skip
	// StartSession entirely; there is no worktree". They already converge in the
	// one direction that matters: ZeroOutput sets this flag, so finalize reads
	// exactly one session-level truth.
	IsQuickChat bool
	// IsOrchestrator marks a session the operator designated an orchestrator;
	// clients list it first in its own status column. Not exclusive.
	IsOrchestrator bool
	// The three stored sources of the session's one level of nesting; the
	// subsession package applies their precedence when the session is read.
	// ParentSessionID is the orchestrator session it was created from,
	// EpicTrackerID the epic ticket an epic run named for it, and
	// ParentTrackerID the parent of its own ticket in the tracker.
	ParentSessionID *string
	EpicTrackerID   *string
	ParentTrackerID *string
	// SplitFromSessionID is the session whose chat wrote this one's pull
	// request and then went on in the next one, stacked on it.
	SplitFromSessionID *string
	CreatedAt          time.Time
	UpdatedAt          time.Time

	// ListRank is the session's optional manual position in the user-facing
	// session list (BOS-1230). Nil — the default for every existing row and
	// every newly created session — means the session keeps its natural
	// CreatedAt-descending position. Non-nil means the user explicitly moved
	// it: ranked sessions sort as a block ahead of every unranked one, and
	// among themselves by rank ascending.
	//
	// The value is a SPARSE ordering key, not a dense index. Gaps are left
	// between adjacent ranks so moving one session writes exactly one row
	// rather than renumbering its siblings, which is what makes "the rest of
	// the list keeps its natural order" a property instead of a special case.
	// Treat it as opaque and compare it only for ordering.
	ListRank *int64

	// Composite display fields, persisted so every client renders the same
	// label/intent/spinner verbatim. Populated by the DisplayStatusComputer in
	// Step 2; for now they round-trip as empty/zero values.
	DisplayLabel   string
	DisplayIntent  int32
	DisplaySpinner bool

	// Last repair-attempt diagnostics, persisted by the repair plugin via
	// HostService.RecordRepairOutcome. Both error fields are empty for clean
	// runs; RunnerError means StartAgentRun never produced a process (eg.
	// claude not on PATH); ExitError means the agent ran but exited non-zero
	// or was signalled. LastRepairAttemptCount is a *consecutive-failure*
	// tally — clean runs reset it to zero, failed runs increment it — which
	// is what the TUI renders as "(3×)" so the suffix doesn't overstate
	// fail → succeed → fail sequences. LastRepairStartedAt is the
	// "an attempt has been recorded" sentinel; it stays nil until the
	// repair plugin runs for the first time on this session.
	LastRepairStartedAt         *time.Time
	LastRepairRunnerError       string
	LastRepairExitError         string
	LastRepairAttemptCount      int
	LastRepairHeadSHA           string
	LastRepairDisplayStatus     int32
	LastRepairReviewFingerprint string
	LastRepairBaseSHA           string

	// Blocked-refusal lane: set when the daemon refused to START a repair
	// chat (a FailedPrecondition displace/reclaim refusal) rather than
	// running one. Recorded for operator visibility without bumping
	// LastRepairAttemptCount or the runner/exit error fields; cleared on
	// every real repair outcome, so a non-empty reason IS the latest
	// repair-related state.
	LastRepairBlockedReason string
	LastRepairBlockedAt     *time.Time

	// SetupError records why the repo's configured setup script failed during
	// worktree creation. A setup-script failure is non-fatal — the session
	// still starts — so this flags the degraded state for the TUI and
	// `boss show`. Empty for clean runs or repos with no setup script.
	SetupError string

	// DismissedAlertKey is the key of the alert the operator last dismissed
	// on this session (BOS-1537); "" means nothing is dismissed. It is one
	// key, not a set: the same alert stays hidden while a different one shows
	// again. DismissedAlertAt is when that dismissal happened (nil = never).
	DismissedAlertKey string
	DismissedAlertAt  *time.Time

	// RunBlockedReason is the reason an unattended run gave when it reported
	// itself BLOCKED; nil means it made no report. It is kept apart from
	// BlockedReason, which other writers overwrite, so finalize still finds it.
	RunBlockedReason *string

	// PRAuthorLogin is the GitHub login of the PR's author and PRTargetBranch
	// the PR's last observed base branch, both read from the open-PR listing.
	// Both are kept after the PR merges or closes and cleared when the
	// session's PR number changes. BaseBranch stays the creation-time base.
	PRAuthorLogin  string
	PRTargetBranch string
}

// AnthropicPool is the pool name of the Anthropic accounts, the ones with no
// third-party upstream. A subagent binding names it when the main agent runs on
// a third-party pool and its subagents should run on Anthropic.
const AnthropicPool = "anthropic"

// SubagentBinding is where a Claude session's or chat's no-model subagents run
// when that is not the main agent's pool. The zero value is "same as the main
// agent".
type SubagentBinding struct {
	// Pool is a third-party upstream name or AnthropicPool.
	Pool string
	// AccountID is the account in Pool the subagents' requests use now. It
	// follows rotation inside the pool and never leaves it.
	AccountID string
	// Model is the id Claude Code stamps on a subagent that names no model
	// (its CLAUDE_CODE_SUBAGENT_MODEL). The failover proxy matches it exactly.
	Model string
}

// IsSet reports whether subagents run on a pool of their own.
func (b SubagentBinding) IsSet() bool { return b.Pool != "" }

// SubagentBinding is the session's own binding.
func (s *Session) SubagentBinding() SubagentBinding {
	if s == nil || s.SubagentPool == "" {
		return SubagentBinding{}
	}
	b := SubagentBinding{Pool: s.SubagentPool, Model: s.SubagentModel}
	if s.SubagentAccountID != nil {
		b.AccountID = *s.SubagentAccountID
	}
	return b
}
