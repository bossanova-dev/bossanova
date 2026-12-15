package domain

import (
	"errors"
	"time"

	"github.com/recurser/bossd/internal/domain/agenttelemetry"
)

// AgentRun is one daemon-observed AgentRunner.StartAgentRun lifecycle.
type AgentRun struct {
	ID             string
	SessionID      string
	AgentSessionID string
	AgentName      string
	// Model is the model the run asked for. ResolvedModel is the one the
	// provider reported serving it, or "" when its transcript named none.
	Model                string
	ResolvedModel        string
	Effort               string
	StartedAt            time.Time
	StoppedAt            *time.Time
	StopReason           string
	ParentModelCallCount int64
	ChildModelCallCount  int64
	ToolCallCount        int64
	SubagentCount        int64
	DirectSubagentCount  int64
	// TokenUsage covers the whole tree: the parent and every child span.
	agenttelemetry.TokenUsage
	// ReviewerDispatchCount is how many reviewer subagents the run dispatched —
	// worker prompts leading with the `[bs-reviewer-dispatch]` marker.
	ReviewerDispatchCount int64
	// TerminalState is the boss-build terminal state the run ended in, or "".
	TerminalState   string
	IsBackfilled    bool
	RepoDisplayName string
	// ChatRole and CronJobName place the run in a pipeline stage: the role of
	// the chat it ran in, and the cron job that started its session ("" for
	// none). Both are read from the chat and session, never stored per run.
	ChatRole    AgentChatRole
	CronJobName string
	Children    []AgentRunChild
}

// AgentRunChild is one child span attributed to an agent run.
type AgentRunChild struct {
	ID             string
	AgentRunID     string
	AgentSessionID string
	ParentAgentID  string
	SpawnDepth     int32
	StartedAt      time.Time
	StoppedAt      *time.Time
	ModelCallCount int64
	ToolCallCount  int64
	// Model is the model the provider reported serving the child.
	Model string
	agenttelemetry.TokenUsage
}

// CarriesModelSplit is whether the child names its model or reports an
// input-side kind, the data that splits a run's usage by model.
func (c AgentRunChild) CarriesModelSplit() bool {
	return c.Model != "" || c.ReportsInputSide()
}

type AgentRunTelemetry struct {
	ParentModelCallCount int64
	ChildModelCallCount  int64
	ToolCallCount        int64
	SubagentCount        int64
	DirectSubagentCount  int64
	ResolvedModel        string
	agenttelemetry.TokenUsage
	ReviewerDispatchCount int64
	TerminalState         string
	Children              []AgentRunChild
}

type AgentRunFilter struct {
	SessionID         string
	AgentName         string
	RepoDisplayName   string
	Since             *time.Time
	Until             *time.Time
	IncludeOpen       bool
	IncludeAllReasons bool
	IncludeBackfilled bool
	OmitChildren      bool
}

// AgentRunBackfillParams bounds a transcript replay.
type AgentRunBackfillParams struct {
	Since *time.Time
	Until *time.Time
}

type AgentRunBackfillSummary struct {
	InsertedCount int64
	SkippedCount  int64
}

// CarriesModelSplit is whether the telemetry names a model or reports an
// input-side kind on the run or any child. A recorder that carries neither
// (the RecordRunTelemetry RPC) sees less than one that read the transcript.
func (t AgentRunTelemetry) CarriesModelSplit() bool {
	if t.ResolvedModel != "" || t.ReportsInputSide() {
		return true
	}
	for _, child := range t.Children {
		if child.CarriesModelSplit() {
			return true
		}
	}
	return false
}

// AgentRunTelemetryFromCounts translates transcript counts into persisted run telemetry.
func AgentRunTelemetryFromCounts(counts agenttelemetry.Counts) AgentRunTelemetry {
	out := AgentRunTelemetry{
		ParentModelCallCount: counts.ParentModelCallCount,
		ChildModelCallCount:  counts.ChildModelCallCount,
		ToolCallCount:        counts.ToolCallCount,
		SubagentCount:        counts.SubagentCount,
		DirectSubagentCount:  counts.DirectSubagentCount,
		ResolvedModel:        counts.Model,
		TokenUsage:           counts.TokenUsage,

		ReviewerDispatchCount: counts.ReviewerDispatchCount,
		TerminalState:         counts.TerminalState,
	}
	for _, child := range counts.Children {
		out.Children = append(out.Children, AgentRunChild{
			AgentSessionID: child.AgentSessionID,
			ParentAgentID:  child.ParentAgentID,
			SpawnDepth:     child.SpawnDepth,
			StartedAt:      child.StartedAt,
			StoppedAt:      child.StoppedAt,
			ModelCallCount: child.ModelCallCount,
			ToolCallCount:  child.ToolCallCount,
			Model:          child.Model,
			TokenUsage:     child.TokenUsage,
		})
	}
	return out
}

// ErrAuthMismatch indicates a bearer token does not match its registered run.
var ErrAuthMismatch = errors.New("agent run auth mismatch")

// ErrAgentRunNotFound indicates an agent session has no registered run.
var ErrAgentRunNotFound = errors.New("agent run not found")

const (
	AgentRunStopClean          = "clean"
	AgentRunStopStopped        = "stopped"
	AgentRunStopUsageExhausted = "usage_exhausted"
	AgentRunStopRateLimited    = "rate_limited"
	AgentRunStopDaemonRestart  = "daemon_restart"
	AgentRunStopUnknown        = "unknown"
)

const (
	AgentRunTerminalReviewReady = "REVIEW_READY"
	AgentRunTerminalPartial     = "PARTIAL"
	AgentRunTerminalBlocked     = "BLOCKED"
	AgentRunTerminalNoChange    = "NO_CHANGE"
	AgentRunTerminalUnrecorded  = ""
)
