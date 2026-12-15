package diagnostics

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/recurser/boss/api/cli/cliutil"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/bossmcp"
)

const (
	costQueryTimeout    = 10 * time.Second
	costBackfillTimeout = 30 * time.Minute
)

func (deps *Group) costCmd() *cobra.Command {
	var opts costOptions
	cmd := &cobra.Command{
		Use:   "cost [session-id]",
		Short: "Report agent run cost telemetry",
		Long: "Report daemon-recorded agent run cost telemetry.\n\n" +
			"`boss tail` shows raw service and agent logs, but it has no per-turn structure and cannot answer wall-clock, token, model-call, subagent, or parent-only-time questions.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return deps.runCost(cmd, args, opts)
		},
	}
	q := &opts.Query
	cmd.Flags().StringVar(&q.Agent, "agent", "", "only include runs for this agent")
	cmd.Flags().StringVar(&q.Repo, "repo", "", "only include runs for this repo display name")
	cmd.Flags().StringVar(&q.Since, "since", "", "only include runs starting at or after this RFC3339 time or YYYY-MM-DD date")
	cmd.Flags().StringVar(&q.Until, "until", "", "only include runs starting before this RFC3339 time or YYYY-MM-DD date")
	cmd.Flags().BoolVar(&q.IncludeOpen, "include-open", false, "include runs without a recorded stop")
	cmd.Flags().BoolVar(&q.IncludeAll, "include-all", false, "include daemon_restart and unknown stop reasons")
	cmd.Flags().BoolVar(&q.IncludeBackfilled, "include-backfilled", false, "include backfilled rows in aggregate medians")
	cmd.Flags().StringSliceVar(&q.GroupBy, "by", nil, "split token usage by agent, stage, cron or model (repeat or comma-separate); parent and subagent usage are always split")
	cmd.Flags().IntVar(&q.Limit, "limit", 0, "list at most this many of the newest runs (0 lists all)")
	cmd.Flags().BoolVar(&opts.Backfill, "backfill", false, "backfill local transcript archives into the daemon run-cost table")
	_ = cmd.Flags().MarkHidden("backfill")
	cmd.Flags().Bool(cliutil.JSONFlagName, false, "emit JSON")
	return cmd
}

// costOptions is the get_run_cost query plus the CLI-only backfill switch.
type costOptions struct {
	Query    bossmcp.AgentRunCostArgs
	Backfill bool
}

type runCostClient interface {
	GetRunCost(ctx context.Context, req *pb.GetRunCostRequest) (*pb.GetRunCostResponse, error)
}

func (deps *Group) runCost(cmd *cobra.Command, args []string, opts costOptions) error {
	asJSON, _ := cmd.Flags().GetBool(cliutil.JSONFlagName)
	c, err := deps.newClient(cmd)
	if err != nil {
		return cliutil.EmitJSONFailure(cmd, asJSON, err)
	}
	rc, ok := c.(runCostClient)
	if !ok {
		return cliutil.EmitJSONFailure(cmd, asJSON, fmt.Errorf("client does not support run cost telemetry"))
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), costRequestTimeout(opts))
	defer cancel()

	query := opts.Query
	if len(args) == 1 {
		query.SessionID, err = cliutil.ResolveSessionID(c, ctx, args[0])
		if err != nil {
			return cliutil.EmitJSONFailure(cmd, asJSON, err)
		}
	}
	req, err := query.Request()
	if errors.Is(err, bossmcp.ErrUnknownRunCostGroup) {
		err = fmt.Errorf("--by: %w", err)
	}
	if err != nil {
		return cliutil.EmitJSONFailure(cmd, asJSON, err)
	}
	req.ShouldBackfill = opts.Backfill
	if opts.Backfill {
		if err := validateCostBackfillRequest(req); err != nil {
			return cliutil.EmitJSONFailure(cmd, asJSON, err)
		}
	}
	resp, err := rc.GetRunCost(ctx, req)
	if err != nil {
		return cliutil.EmitJSONFailure(cmd, asJSON, err)
	}
	if asJSON {
		return cliutil.EmitJSON(cmd, bossmcp.NewAgentRunCostReport(resp, query.Limit))
	}
	if opts.Backfill {
		sum := resp.GetBackfillSummary()
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Backfill complete: inserted %d, skipped %d\n", sum.GetInsertedCount(), sum.GetSkippedCount())
		return nil
	}
	if query.SessionID != "" {
		renderSingleRunCosts(cmd, resp.GetRuns(), query.Limit)
	} else {
		renderAggregateRunCost(cmd, resp.GetAggregate())
	}
	if groupBy := req.GetGroupBy(); len(groupBy) > 0 {
		renderUsageGroups(cmd.OutOrStdout(), groupBy, resp.GetUsageGroups(), len(resp.GetRuns()) > 0)
	}
	return nil
}

func costRequestTimeout(opts costOptions) time.Duration {
	if opts.Backfill {
		return costBackfillTimeout
	}
	return costQueryTimeout
}

func renderSingleRunCosts(cmd *cobra.Command, runs []*pb.AgentRunCost, limit int) {
	out := cmd.OutOrStdout()
	if len(runs) == 0 {
		_, _ = fmt.Fprintln(out, "No agent runs recorded for this session.")
		return
	}
	total := len(runs)
	if limit > 0 && total > limit {
		runs = runs[:limit]
	}
	for _, run := range runs {
		_, _ = fmt.Fprintf(out, "%s  %s  %s\n", run.GetId(), run.GetAgentName(), runCostDuration(run.GetWallClockMs()))
		_, _ = fmt.Fprintf(out, "  stop: %s%s\n", run.GetStopReason(), openSuffix(run.GetIsOpen()))
		_, _ = fmt.Fprintf(out, "  model: %s  effort: %s\n", notRecorded(run.GetModel(), "model"), notRecorded(run.GetEffort(), "requires BOS-1031"))
		_, _ = fmt.Fprintf(out, "  model calls: parent %d, child %d  tools: %d  subagents: %d direct / %d total\n",
			run.GetParentModelCallCount(), run.GetChildModelCallCount(), run.GetToolCallCount(), run.GetDirectSubagentCount(), run.GetSubagentCount())
		_, _ = fmt.Fprintf(out, "  tokens: output %s, reasoning %s\n", optionalIntString(run.OutputTokenCount), optionalIntString(run.ReasoningTokenCount))
		_, _ = fmt.Fprintf(out, "  reviewer dispatches: %s  terminal state: %s\n",
			reviewerDispatchString(run), notRecorded(run.GetTerminalState(), "no terminal state printed"))
		if run.GetHasParallelism() {
			_, _ = fmt.Fprintf(out, "  parallelism: %.2fx with %.0f%% child coverage  parent-only: %s\n",
				run.GetParallelism(), run.GetChildCoverage()*100, runCostDuration(run.GetParentOnlyMs()))
		} else {
			_, _ = fmt.Fprintf(out, "  parallelism: not applicable with 0%% child coverage  parent-only: %s\n", runCostDuration(run.GetParentOnlyMs()))
		}
	}
	if len(runs) < total {
		_, _ = fmt.Fprintf(out, "Showing the newest %d of %d runs; raise --limit to see more.\n", len(runs), total)
	}
}

func renderAggregateRunCost(cmd *cobra.Command, agg *pb.RunCostAggregate) {
	out := cmd.OutOrStdout()
	if agg == nil || agg.GetRunCount() == 0 {
		_, _ = fmt.Fprintln(out, "No agent runs matched the filters.")
		renderExcludedRunHint(out, agg)
		return
	}
	_, _ = fmt.Fprintf(out, "Runs: %d across %d sessions\n", agg.GetRunCount(), agg.GetSessionCount())
	_, _ = fmt.Fprintf(out, "Median wall clock per session: %s\n", optionalDurationString(agg.MedianSessionWallClockMs))
	_, _ = fmt.Fprintf(out, "Median wall clock per agent run: %s\n", optionalDurationString(agg.MedianRunWallClockMs))
	_, _ = fmt.Fprintf(out, "Median parent-only per session: %s\n", optionalDurationString(agg.MedianSessionParentOnlyMs))
	_, _ = fmt.Fprintf(out, "Median parent-only per agent run: %s\n", optionalDurationString(agg.MedianRunParentOnlyMs))
	_, _ = fmt.Fprintf(out, "Median parallelism: %s\n", optionalFloatString(agg.MedianParallelism))
	_, _ = fmt.Fprintf(out, "Median reviewer dispatches per run: %s\n", optionalIntString(agg.MedianReviewerDispatchCount))
	_, _ = fmt.Fprintf(out, "Terminal states: %s\n", terminalStateMixString(agg.GetTerminalStateMix()))
	_, _ = fmt.Fprintf(out, "Backfilled rows included: %d; excluded by default unless --include-backfilled: %d\n",
		agg.GetBackfilledIncludedCount(), agg.GetBackfilledExcludedCount())
	_, _ = fmt.Fprintf(out, "Open rows excluded by default unless --include-open: %d\n", agg.GetOpenExcludedCount())
	_, _ = fmt.Fprintf(out, "Effort not recorded: %d; review rounds not recorded: %d\n", agg.GetNoEffortCount(), agg.GetNoReviewRoundLedgerCount())
}

func renderExcludedRunHint(out interface{ Write([]byte) (int, error) }, agg *pb.RunCostAggregate) {
	if agg == nil {
		return
	}
	if agg.GetOpenExcludedCount() > 0 {
		_, _ = fmt.Fprintf(out, "Open rows excluded by default unless --include-open: %d\n", agg.GetOpenExcludedCount())
	}
	if agg.GetBackfilledExcludedCount() > 0 {
		_, _ = fmt.Fprintf(out, "Backfilled rows excluded by default unless --include-backfilled: %d\n", agg.GetBackfilledExcludedCount())
	}
}

func validateCostBackfillRequest(req *pb.GetRunCostRequest) error {
	if req.GetSessionId() != "" || req.GetAgentName() != "" || req.GetRepoDisplayName() != "" ||
		req.GetShouldIncludeOpen() || req.GetShouldIncludeAll() || req.GetShouldIncludeBackfilled() || len(req.GetGroupBy()) > 0 {
		return fmt.Errorf("--backfill only supports --since and --until filters")
	}
	return nil
}

func protoTimestampString(ts *timestamppb.Timestamp) string {
	if ts == nil {
		return ""
	}
	return ts.AsTime().Format(time.RFC3339Nano)
}

func runCostDuration(ms int64) string {
	if ms <= 0 {
		return "0s"
	}
	return (time.Duration(ms) * time.Millisecond).Round(time.Second).String()
}

func optionalDurationString(v *int64) string {
	if v == nil {
		return "n/a"
	}
	return runCostDuration(*v)
}

// terminalStateMixString renders the mix in a fixed order so two runs of the
// command are diffable. The empty token is a real bucket ("not recorded"), not a
// missing one, so it is named rather than dropped.
func terminalStateMixString(mix map[string]int64) string {
	if len(mix) == 0 {
		return "n/a"
	}
	order := []string{"REVIEW_READY", "PARTIAL", "BLOCKED", "NO_CHANGE", ""}
	seen := map[string]bool{}
	parts := make([]string, 0, len(mix))
	for _, state := range order {
		seen[state] = true
		if count, ok := mix[state]; ok {
			parts = append(parts, fmt.Sprintf("%s %d", terminalStateLabel(state), count))
		}
	}
	extra := make([]string, 0, len(mix))
	for state := range mix {
		if !seen[state] {
			extra = append(extra, state)
		}
	}
	sort.Strings(extra)
	for _, state := range extra {
		parts = append(parts, fmt.Sprintf("%s %d", terminalStateLabel(state), mix[state]))
	}
	return strings.Join(parts, ", ")
}

func terminalStateLabel(state string) string {
	if state == "" {
		return "not recorded"
	}
	return state
}

func optionalIntString(v *int64) string {
	if v == nil {
		return "n/a"
	}
	return fmt.Sprintf("%d", *v)
}

func optionalFloatString(v *float64) string {
	if v == nil {
		return "n/a"
	}
	return fmt.Sprintf("%.2fx", *v)
}

// reviewerDispatchString keeps `boss cost` from printing a confident 0 for a run
// that carries no review telemetry at all. reviewer_dispatch_count is a plain
// int64 on the wire with no not-recorded sentinel of its own, so a row written
// before this telemetry landed reads back as 0 -- indistinguishable, from the
// count alone, from a run that genuinely dispatched no reviewers. Its paired
// terminal_state does carry a sentinel (""), so the pair resolves what neither
// field can alone: both zero-valued means the run never reached the telemetry
// path, and "not recorded" is the honest rendering. A 0 beside a recorded
// terminal state came from a run that did reach it, and is trustworthy.
func reviewerDispatchString(run *pb.AgentRunCost) string {
	if run.GetReviewerDispatchCount() == 0 && run.GetTerminalState() == "" {
		return "not recorded (no review telemetry for this run)"
	}
	return fmt.Sprintf("%d", run.GetReviewerDispatchCount())
}

func notRecorded(value, reason string) string {
	if value != "" {
		return value
	}
	return "not recorded (" + reason + ")"
}

func openSuffix(open bool) string {
	if open {
		return " (open)"
	}
	return ""
}
