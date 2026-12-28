package domain

import (
	"time"

	"github.com/recurser/bossalib/models"
)

// CronJobOutcome is the result recorded after a cron job's session is finalized.
type CronJobOutcome string

const (
	CronJobOutcomeDeletedNoChanges  CronJobOutcome = "deleted_no_changes"
	CronJobOutcomePRCreated         CronJobOutcome = "pr_created"
	CronJobOutcomePRSkippedNoGitHub CronJobOutcome = "pr_skipped_no_github"
	CronJobOutcomePRFailed          CronJobOutcome = "pr_failed"
	CronJobOutcomeChatSpawnFailed   CronJobOutcome = "chat_spawn_failed"
	CronJobOutcomeCleanupFailed     CronJobOutcome = "cleanup_failed"
	CronJobOutcomeFailedRecovered   CronJobOutcome = "failed_recovered"
	// CronJobOutcomeFireFailed records a fire that never reached a session —
	// e.g. the scheduler's CreateSession call returned an error. Distinct
	// from the later-pipeline failure outcomes (PRFailed, ChatSpawnFailed).
	CronJobOutcomeFireFailed CronJobOutcome = "fire_failed"
	// CronJobOutcomeGated records a fire that was skipped because the job's
	// gate_command RAN and exited non-zero, indicating the gate condition was
	// not met. This is a healthy skip: the gate was consulted and said no.
	CronJobOutcomeGated CronJobOutcome = "gated"
	// CronJobOutcomeGateFailed records a fire that was skipped because the
	// job's gate_command could NOT be evaluated at all — it timed out, could
	// not be launched, was not executable, was never configured, or the shell
	// reported it missing (exit 127) or unrunnable (exit 126). The fire is
	// still blocked (the gate contract fails closed), but the gate condition is
	// UNKNOWN rather than false, so this must never be reported as the healthy
	// `gated` skip. That conflation is what kept the BOS-880 PATH incident
	// invisible: eighteen PRs backed up behind a cron history that looked like
	// a quiet, healthy backlog sweep (BOS-881). It derives cron STATUS FAILED
	// via isCronFailureOutcome so a broken gate is red and escalatable.
	CronJobOutcomeGateFailed CronJobOutcome = "gate_failed"
	// CronJobOutcomePRNoChanges records a run that produced no real work — the
	// branch carries only the empty draft-PR bootstrap commit (or otherwise has
	// an empty diff against its base), so any attached PR is a no-op. Two paths
	// record it: the headless (detach) empty-run guard, and finalize's
	// mark-ready backstop, which refuses to advertise an empty-diff PR as
	// reviewable and applies to cron runs too (BOS-591). It is an attention
	// outcome (see needsAttention): the session is Blocked rather than surfaced
	// as a green ready-for-review PR, so a headless /boss-epic driver
	// fail-isolates the dead session instead of merging an empty PR. It is
	// deliberately distinct from pr_failed, which means something actually broke.
	CronJobOutcomePRNoChanges CronJobOutcome = "pr_no_changes"
	// CronJobOutcomeWorktreeGone records a finalize that ran against a session
	// whose worktree is already gone — e.g. the session was archived/removed
	// (ArchiveSession deletes the worktree but leaves the row in an
	// implementing state) before a late Stop hook or stranded-cron sweep tried
	// to finalize it. `git status` against the missing path fails, but this is a
	// benign no-op, NOT a PR/housekeeping failure: there is nothing left to
	// finalize. It is therefore a non-attention outcome (needsAttention ==
	// false, no scary blocked_reason) and a benign cron STATUS (not FAILED) —
	// distinct from pr_failed, which means the agent ran and only PR creation
	// failed against a live worktree.
	CronJobOutcomeWorktreeGone CronJobOutcome = "worktree_gone"
	// CronJobOutcomeKeptUnsavedWork records a run with no commit and no tracked
	// change whose worktree still holds work that exists nowhere else, or could
	// not be checked (BOS-3091). The worktree and session stay, and the session
	// says why. Not a failure: nothing went wrong.
	//
	// No dated API version bump: bosso relays last_run_outcome from
	// version-skewed daemons as an opaque string no client branches on, and the
	// derived last_run_status stays idle, as for deleted_no_changes. See
	// docs/structure/contracts.md#skipping-a-bump-justify-it-in-the-diff.
	CronJobOutcomeKeptUnsavedWork CronJobOutcome = "kept_unsaved_work"
	// CronJobOutcomeZeroOutput records a successful no-worktree cron run.
	CronJobOutcomeZeroOutput CronJobOutcome = "zero_output"
	// CronJobOutcomeRunBlocked records a run that reported it ended BLOCKED on
	// a person (`boss session finish --blocked`). Finalize left its PR draft and
	// Blocked the session with the run's reason. It is an attention outcome, not
	// a cron failure: the agent ran.
	CronJobOutcomeRunBlocked CronJobOutcome = "run_blocked"
	// CronJobOutcomeSystemBusy records a scheduled run that is waiting because
	// the computer is short of processor or memory (ShouldRespectSystemLoad).
	CronJobOutcomeSystemBusy CronJobOutcome = "system_busy"
	// CronJobOutcomeMaxConcurrent records a run dropped because as many of the
	// job's runs as MaxConcurrentRunCount allows were already working.
	CronJobOutcomeMaxConcurrent CronJobOutcome = "max_concurrent_runs"
	// CronJobOutcomeChatDelivered records a run posted into the job's target
	// chat. It has no session.
	CronJobOutcomeChatDelivered CronJobOutcome = "chat_delivered"
	// CronJobOutcomeChatBusy records a run a skip job dropped because its
	// target chat was still working, waiting on an answer or rate limited.
	CronJobOutcomeChatBusy CronJobOutcome = "chat_busy"
	// CronJobOutcomeChatDraft records a run dropped because unsent text sat in
	// the target chat's input box; typing over it would have lost it.
	CronJobOutcomeChatDraft CronJobOutcome = "chat_draft_pending"
)

// Reasons bossd disables a job itself (CronJob.DisabledReason). Clients map
// them to words.
const (
	CronDisabledSessionArchived = "target_session_archived"
	CronDisabledSessionDeleted  = "target_session_deleted"
	CronDisabledChatMissing     = "target_chat_missing"
)

// CronJob represents a scheduled prompt that fires on a cron expression.
type CronJob struct {
	ID                    string
	RepoID                string
	Name                  string
	Prompt                string
	Schedule              string
	Timezone              *string // IANA name; nil = daemon-local
	AgentName             string
	Model                 string // opaque agent model id; "" = plugin default.
	Effort                string // opaque agent reasoning effort; "" = plugin default.
	IsEnabled             bool
	GateCommand           string // shell command run before firing; non-zero exit skips the run
	ShouldRunSetupCommand bool   // whether to run the repo setup script before the agent session
	// IsZeroOutput marks the job as intended to fire with no worktree, branch, or
	// PR, because the run is expected to produce no repo changes. Persisted and
	// echoed back only — nothing honours it yet, so a job with this set still
	// fires exactly as it does today (BOS-543).
	IsZeroOutput bool
	// ConcurrencyPolicy decides what a fire does while this job's previous run
	// is still in progress. Defaults to skip.
	ConcurrencyPolicy models.CronJobConcurrencyPolicy
	// MaxConcurrentRunCount caps how many of an allow_concurrent job's runs may
	// be working at once; 0 = no limit.
	MaxConcurrentRunCount int
	// ShouldRespectSystemLoad makes a scheduled fire wait while the computer is
	// short of processor or memory.
	ShouldRespectSystemLoad bool
	// ManagedBy is the config-ownership marker: "boss-project:<project>" for a
	// row a project config created or adopted, "" for a hand-made row (BOS-1489).
	ManagedBy string
	// TargetChatID is the agent_session_id of the chat each fire posts the
	// prompt into; "" starts a new session on each fire.
	TargetChatID string
	// LastRunChatID is the chat the last run was posted into; "" = none.
	LastRunChatID string
	// DisabledReason says why bossd switched the job off itself; "" = it did not.
	DisabledReason   string
	LastRunSessionID *string
	LastRunAgentName string
	LastRunAt        *time.Time
	LastRunOutcome   *CronJobOutcome
	// ConsecutiveFailedFireCount counts the fires since the last successful
	// spawn that never reached a session. A failed fire creates no session, so
	// this is the only durable trace of a cron that keeps failing to start.
	ConsecutiveFailedFireCount int
	// LastFireError summarises the most recent failed fire ("" = none). It is
	// kept after a later success, for diagnosis.
	LastFireError    string
	LastFireFailedAt *time.Time
	NextRunAt        *time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
}
