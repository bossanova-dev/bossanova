package diagnostics

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/recurser/boss/internal/domain/display"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// costGroupDimensions names each dimension's key column, in the order the
// table prints them.
var costGroupDimensions = []struct {
	header string
	dim    pb.RunCostGroupDimension
}{
	{"AGENT", pb.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_AGENT},
	{"STAGE", pb.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_STAGE},
	{"CRON", pb.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_CRON_JOB},
	{"MODEL", pb.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_MODEL},
}

// renderUsageGroups prints the --by table. A daemon groups every run it
// returns, so runs without groups mean the daemon predates --by.
func renderUsageGroups(out io.Writer, dims []pb.RunCostGroupDimension, groups []*pb.RunCostUsageGroup, hasRuns bool) {
	_, _ = fmt.Fprintln(out)
	switch {
	case len(groups) == 0 && hasRuns:
		_, _ = fmt.Fprintln(out, "The daemon returned no usage groups; it may be too old to support --by. Upgrade bossd and retry.")
		return
	case len(groups) == 0:
		_, _ = fmt.Fprintln(out, "No usage to group.")
		return
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	var header []string
	for _, d := range costGroupDimensions {
		if hasDimension(dims, d.dim) {
			header = append(header, d.header)
		}
	}
	header = append(header, "SPAN", "RUNS", "SPANS", "CALLS", "INPUT", "CACHE READ", "CACHE WRITE", "OUTPUT", "REASONING")
	_, _ = fmt.Fprintln(w, strings.Join(header, "\t"))
	for _, g := range groups {
		var row []string
		for _, d := range costGroupDimensions {
			if hasDimension(dims, d.dim) {
				row = append(row, usageGroupKeyLabel(d.dim, g))
			}
		}
		row = append(row, spanLabel(g.GetIsSubagent()),
			fmt.Sprint(g.GetRunCount()), fmt.Sprint(g.GetSpanCount()), fmt.Sprint(g.GetModelCallCount()),
			optionalIntString(g.InputTokenCount), optionalIntString(g.CacheReadTokenCount),
			optionalIntString(g.CacheCreationTokenCount), optionalIntString(g.OutputTokenCount),
			optionalIntString(g.ReasoningTokenCount))
		_, _ = fmt.Fprintln(w, strings.Join(row, "\t"))
	}
	_ = w.Flush()
}

func hasDimension(dims []pb.RunCostGroupDimension, dim pb.RunCostGroupDimension) bool {
	for _, d := range dims {
		if d == dim {
			return true
		}
	}
	return false
}

func usageGroupKeyLabel(dim pb.RunCostGroupDimension, g *pb.RunCostUsageGroup) string {
	switch dim {
	case pb.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_AGENT:
		return orUnknown(g.GetAgentName())
	case pb.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_STAGE:
		return orUnknown(display.ChatRoleName(g.GetChatRole()))
	case pb.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_CRON_JOB:
		if g.GetCronJobName() == "" {
			return "-"
		}
		return g.GetCronJobName()
	case pb.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_MODEL:
		if g.GetModel() != "" && !g.GetIsModelResolved() {
			return g.GetModel() + " (requested)"
		}
		return orUnknown(g.GetModel())
	default:
		return ""
	}
}

func spanLabel(isSubagent bool) string {
	if isSubagent {
		return "subagent"
	}
	return "parent"
}

func orUnknown(value string) string {
	if value == "" {
		return "unknown"
	}
	return value
}
