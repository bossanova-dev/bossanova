package bossmcp

import (
	"errors"
	"fmt"
	"strings"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// AgentRunCostArgs is the get_run_cost query, shared with `boss cost` so both
// surfaces accept the same filters and group names.
type AgentRunCostArgs struct {
	SessionID         string   `json:"session_id,omitempty" jsonschema:"this session's runs (id or prefix)"`
	Agent             string   `json:"agent,omitempty" jsonschema:"agent runner"`
	Repo              string   `json:"repo,omitempty" jsonschema:"repo display name"`
	Since             string   `json:"since,omitempty" jsonschema:"runs from this RFC3339 time or YYYY-MM-DD"`
	Until             string   `json:"until,omitempty" jsonschema:"runs before this RFC3339 time or YYYY-MM-DD"`
	IncludeOpen       bool     `json:"include_open,omitempty" jsonschema:"include runs with no stop"`
	IncludeAll        bool     `json:"include_all,omitempty" jsonschema:"include daemon_restart and unknown stops"`
	IncludeBackfilled bool     `json:"include_backfilled,omitempty" jsonschema:"count backfilled runs in medians"`
	GroupBy           []string `json:"group_by,omitempty" jsonschema:"any of agent, stage, cron, model: adds usage_groups, split parent vs subagent"`
	Limit             int      `json:"limit,omitempty" jsonschema:"newest runs listed (default 20, max 200)"`
}

// ErrUnknownRunCostGroup marks a group name that is not agent, stage, cron or
// model, so each surface can name its own argument in the error.
var ErrUnknownRunCostGroup = errors.New("unknown group")

// runCostGroupNames maps each group name onto its wire dimension, in the
// order Request returns them.
var runCostGroupNames = []struct {
	name string
	dim  pb.RunCostGroupDimension
}{
	{"agent", pb.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_AGENT},
	{"stage", pb.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_STAGE},
	{"cron", pb.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_CRON_JOB},
	{"model", pb.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_MODEL},
}

// Request parses the args into a GetRunCostRequest. GroupBy entries may be
// comma-separated; the dimensions come back in agent, stage, cron, model
// order, each once.
func (a AgentRunCostArgs) Request() (*pb.GetRunCostRequest, error) {
	since, err := parseRunCostTime(a.Since)
	if err != nil {
		return nil, err
	}
	until, err := parseRunCostTime(a.Until)
	if err != nil {
		return nil, err
	}
	groupBy, err := parseRunCostGroupBy(a.GroupBy)
	if err != nil {
		return nil, err
	}
	if a.Limit < 0 {
		return nil, fmt.Errorf("limit %d: use 0 or more", a.Limit)
	}
	return &pb.GetRunCostRequest{
		SessionId:               a.SessionID,
		AgentName:               a.Agent,
		RepoDisplayName:         a.Repo,
		Since:                   since,
		Until:                   until,
		ShouldIncludeOpen:       a.IncludeOpen,
		ShouldIncludeAll:        a.IncludeAll,
		ShouldIncludeBackfilled: a.IncludeBackfilled,
		GroupBy:                 groupBy,
	}, nil
}

func parseRunCostGroupBy(values []string) ([]pb.RunCostGroupDimension, error) {
	asked := map[string]bool{}
	for _, value := range values {
		for _, name := range strings.Split(value, ",") {
			name = strings.ToLower(strings.TrimSpace(name))
			if name == "" {
				continue
			}
			if !isRunCostGroupName(name) {
				return nil, fmt.Errorf("%w %q: use agent, stage, cron or model", ErrUnknownRunCostGroup, name)
			}
			asked[name] = true
		}
	}
	var dims []pb.RunCostGroupDimension
	for _, g := range runCostGroupNames {
		if asked[g.name] {
			dims = append(dims, g.dim)
		}
	}
	return dims, nil
}

func isRunCostGroupName(name string) bool {
	for _, g := range runCostGroupNames {
		if g.name == name {
			return true
		}
	}
	return false
}

func parseRunCostTime(value string) (*timestamppb.Timestamp, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return timestamppb.New(t), nil
	}
	t, err := time.Parse("2006-01-02", value)
	if err != nil {
		return nil, fmt.Errorf("parse time %q: use RFC3339 or YYYY-MM-DD", value)
	}
	return timestamppb.New(t), nil
}

// RunCostReport is the JSON shape of `boss cost --json` and get_run_cost.
// The summary fields come before runs so a reader that truncates a long
// report still sees them.
type RunCostReport struct {
	Aggregate       RunCostAggregateReport    `json:"aggregate"`
	BackfillSummary RunCostBackfillReport     `json:"backfill_summary"`
	UsageGroups     []RunCostUsageGroupReport `json:"usage_groups,omitempty"`
	RunLimit        *RunCostRunLimitReport    `json:"run_limit,omitempty"`
	Runs            []AgentRunCostReport      `json:"runs"`
}

// RunCostRunLimitReport says how a limit cut the run list, which keeps the
// newest runs.
type RunCostRunLimitReport struct {
	Limit           int  `json:"limit"`
	MatchedRunCount int  `json:"matched_run_count"`
	IsTruncated     bool `json:"is_truncated"`
}

// AgentRunCostReport is one run in a RunCostReport.
type AgentRunCostReport struct {
	ID                   string   `json:"id"`
	SessionID            string   `json:"session_id"`
	AgentSessionID       string   `json:"agent_session_id"`
	AgentName            string   `json:"agent_name"`
	RepoDisplayName      string   `json:"repo_display_name"`
	Model                string   `json:"model"`
	ResolvedModel        string   `json:"resolved_model"`
	Effort               string   `json:"effort"`
	StartedAt            string   `json:"started_at"`
	StoppedAt            *string  `json:"stopped_at"`
	StopReason           string   `json:"stop_reason"`
	IsOpen               bool     `json:"is_open"`
	IsBackfilled         bool     `json:"is_backfilled"`
	WallClockMs          int64    `json:"wall_clock_ms"`
	ParentOnlyMs         int64    `json:"parent_only_ms"`
	Parallelism          *float64 `json:"parallelism"`
	ChildCoverage        *float64 `json:"child_coverage"`
	ParentModelCallCount int64    `json:"parent_model_call_count"`
	ChildModelCallCount  int64    `json:"child_model_call_count"`
	ToolCallCount        int64    `json:"tool_call_count"`
	SubagentCount        int64    `json:"subagent_count"`
	DirectSubagentCount  int64    `json:"direct_subagent_count"`
	OutputTokenCount     *int64   `json:"output_token_count"`
	ReasoningTokenCount  *int64   `json:"reasoning_token_count"`

	InputTokenCount         *int64 `json:"input_token_count"`
	CacheReadTokenCount     *int64 `json:"cache_read_token_count"`
	CacheCreationTokenCount *int64 `json:"cache_creation_token_count"`
	ChatRole                string `json:"chat_role"`
	CronJobName             string `json:"cron_job_name"`

	ReviewerDispatchCount int64  `json:"reviewer_dispatch_count"`
	TerminalState         string `json:"terminal_state"`
}

// RunCostAggregateReport is the aggregate in a RunCostReport.
type RunCostAggregateReport struct {
	RunCount                  int64    `json:"run_count"`
	SessionCount              int64    `json:"session_count"`
	BackfilledExcludedCount   int64    `json:"backfilled_excluded_count"`
	BackfilledIncludedCount   int64    `json:"backfilled_included_count"`
	OpenExcludedCount         int64    `json:"open_excluded_count"`
	NoReviewRoundLedgerCount  int64    `json:"no_review_round_ledger_count"`
	NoEffortCount             int64    `json:"no_effort_count"`
	MedianSessionWallClockMs  *int64   `json:"median_session_wall_clock_ms"`
	MedianRunWallClockMs      *int64   `json:"median_run_wall_clock_ms"`
	MedianSessionParentOnlyMs *int64   `json:"median_session_parent_only_ms"`
	MedianRunParentOnlyMs     *int64   `json:"median_run_parent_only_ms"`
	MedianParallelism         *float64 `json:"median_parallelism"`

	TerminalStateMix            map[string]int64 `json:"terminal_state_mix"`
	MedianReviewerDispatchCount *int64           `json:"median_reviewer_dispatch_count"`
}

// RunCostBackfillReport is the backfill summary in a RunCostReport.
type RunCostBackfillReport struct {
	InsertedCount int64 `json:"inserted_count"`
	SkippedCount  int64 `json:"skipped_count"`
}

// RunCostUsageGroupReport is one usage group in a RunCostReport.
type RunCostUsageGroupReport struct {
	Model                   string `json:"model,omitempty"`
	IsModelResolved         bool   `json:"is_model_resolved"`
	ChatRole                string `json:"chat_role,omitempty"`
	CronJobName             string `json:"cron_job_name,omitempty"`
	AgentName               string `json:"agent_name,omitempty"`
	IsSubagent              bool   `json:"is_subagent"`
	RunCount                int64  `json:"run_count"`
	SpanCount               int64  `json:"span_count"`
	ModelCallCount          int64  `json:"model_call_count"`
	InputTokenCount         *int64 `json:"input_token_count"`
	CacheReadTokenCount     *int64 `json:"cache_read_token_count"`
	CacheCreationTokenCount *int64 `json:"cache_creation_token_count"`
	OutputTokenCount        *int64 `json:"output_token_count"`
	ReasoningTokenCount     *int64 `json:"reasoning_token_count"`
}

// NewAgentRunCostReport renders a GetRunCostResponse in the report shape.
// A positive runLimit keeps that many of the daemon's newest-first runs and
// adds run_limit; zero keeps every run.
func NewAgentRunCostReport(resp *pb.GetRunCostResponse, runLimit int) RunCostReport {
	out := RunCostReport{
		Aggregate:       runCostAggregateReport(resp.GetAggregate()),
		BackfillSummary: RunCostBackfillReport{InsertedCount: resp.GetBackfillSummary().GetInsertedCount(), SkippedCount: resp.GetBackfillSummary().GetSkippedCount()},
		UsageGroups:     runCostUsageGroups(resp.GetUsageGroups()),
		Runs:            []AgentRunCostReport{},
	}
	matched := 0
	for _, run := range resp.GetRuns() {
		if run == nil {
			continue
		}
		matched++
		if runLimit <= 0 || len(out.Runs) < runLimit {
			out.Runs = append(out.Runs, agentRunCostReport(run))
		}
	}
	if runLimit > 0 {
		out.RunLimit = &RunCostRunLimitReport{Limit: runLimit, MatchedRunCount: matched, IsTruncated: matched > len(out.Runs)}
	}
	return out
}

func agentRunCostReport(run *pb.AgentRunCost) AgentRunCostReport {
	out := AgentRunCostReport{
		ID:                   run.GetId(),
		SessionID:            run.GetSessionId(),
		AgentSessionID:       run.GetAgentSessionId(),
		AgentName:            run.GetAgentName(),
		RepoDisplayName:      run.GetRepoDisplayName(),
		Model:                run.GetModel(),
		ResolvedModel:        run.GetResolvedModel(),
		Effort:               run.GetEffort(),
		StartedAt:            rfc3339Nano(run.GetStartedAt()),
		StopReason:           run.GetStopReason(),
		IsOpen:               run.GetIsOpen(),
		IsBackfilled:         run.GetIsBackfilled(),
		WallClockMs:          run.GetWallClockMs(),
		ParentOnlyMs:         run.GetParentOnlyMs(),
		ParentModelCallCount: run.GetParentModelCallCount(),
		ChildModelCallCount:  run.GetChildModelCallCount(),
		ToolCallCount:        run.GetToolCallCount(),
		SubagentCount:        run.GetSubagentCount(),
		DirectSubagentCount:  run.GetDirectSubagentCount(),
		OutputTokenCount:     run.OutputTokenCount,
		ReasoningTokenCount:  run.ReasoningTokenCount,

		InputTokenCount:         run.InputTokenCount,
		CacheReadTokenCount:     run.CacheReadTokenCount,
		CacheCreationTokenCount: run.CacheCreationTokenCount,
		ChatRole:                chatRoleName(run.GetChatRole()),
		CronJobName:             run.GetCronJobName(),

		ReviewerDispatchCount: run.GetReviewerDispatchCount(),
		TerminalState:         run.GetTerminalState(),
	}
	if run.GetStoppedAt() != nil {
		stopped := rfc3339Nano(run.GetStoppedAt())
		out.StoppedAt = &stopped
	}
	if run.GetHasParallelism() {
		v := run.GetParallelism()
		out.Parallelism = &v
	}
	if run.GetHasChildCoverage() {
		v := run.GetChildCoverage()
		out.ChildCoverage = &v
	}
	return out
}

func runCostAggregateReport(agg *pb.RunCostAggregate) RunCostAggregateReport {
	if agg == nil {
		agg = &pb.RunCostAggregate{}
	}
	return RunCostAggregateReport{
		RunCount:                  agg.GetRunCount(),
		SessionCount:              agg.GetSessionCount(),
		BackfilledExcludedCount:   agg.GetBackfilledExcludedCount(),
		BackfilledIncludedCount:   agg.GetBackfilledIncludedCount(),
		OpenExcludedCount:         agg.GetOpenExcludedCount(),
		NoReviewRoundLedgerCount:  agg.GetNoReviewRoundLedgerCount(),
		NoEffortCount:             agg.GetNoEffortCount(),
		MedianSessionWallClockMs:  agg.MedianSessionWallClockMs,
		MedianRunWallClockMs:      agg.MedianRunWallClockMs,
		MedianSessionParentOnlyMs: agg.MedianSessionParentOnlyMs,
		MedianRunParentOnlyMs:     agg.MedianRunParentOnlyMs,
		MedianParallelism:         agg.MedianParallelism,

		TerminalStateMix:            agg.GetTerminalStateMix(),
		MedianReviewerDispatchCount: agg.MedianReviewerDispatchCount,
	}
}

func runCostUsageGroups(groups []*pb.RunCostUsageGroup) []RunCostUsageGroupReport {
	var out []RunCostUsageGroupReport
	for _, g := range groups {
		if g == nil {
			continue
		}
		out = append(out, RunCostUsageGroupReport{
			Model:                   g.GetModel(),
			IsModelResolved:         g.GetIsModelResolved(),
			ChatRole:                chatRoleName(g.GetChatRole()),
			CronJobName:             g.GetCronJobName(),
			AgentName:               g.GetAgentName(),
			IsSubagent:              g.GetIsSubagent(),
			RunCount:                g.GetRunCount(),
			SpanCount:               g.GetSpanCount(),
			ModelCallCount:          g.GetModelCallCount(),
			InputTokenCount:         g.InputTokenCount,
			CacheReadTokenCount:     g.CacheReadTokenCount,
			CacheCreationTokenCount: g.CacheCreationTokenCount,
			OutputTokenCount:        g.OutputTokenCount,
			ReasoningTokenCount:     g.ReasoningTokenCount,
		})
	}
	return out
}

// chatRoleName renders a role as the lower-case stage name `boss` prints,
// empty when unset or unknown.
func chatRoleName(r pb.ChatRole) string {
	if _, known := pb.ChatRole_name[int32(r)]; !known || r == pb.ChatRole_CHAT_ROLE_UNSPECIFIED {
		return ""
	}
	return strings.ToLower(strings.TrimPrefix(r.String(), "CHAT_ROLE_"))
}

func rfc3339Nano(ts *timestamppb.Timestamp) string {
	if ts == nil {
		return ""
	}
	return ts.AsTime().Format(time.RFC3339Nano)
}
