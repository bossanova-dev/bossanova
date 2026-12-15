package diagnostics

import (
	"bytes"
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func usageGroupsFixture() []*pb.RunCostUsageGroup {
	n := func(v int64) *int64 { return &v }
	return []*pb.RunCostUsageGroup{
		{Model: "claude-opus-5-5", IsModelResolved: true, ChatRole: pb.ChatRole_CHAT_ROLE_BUILD, RunCount: 1, SpanCount: 1, ModelCallCount: 3,
			InputTokenCount: n(3), CacheReadTokenCount: n(300), CacheCreationTokenCount: n(50), OutputTokenCount: n(35)},
		{Model: "claude-sonnet-5", IsModelResolved: true, ChatRole: pb.ChatRole_CHAT_ROLE_BUILD, IsSubagent: true, RunCount: 1, SpanCount: 1, ModelCallCount: 2,
			InputTokenCount: n(7), CacheReadTokenCount: n(50), CacheCreationTokenCount: n(20), OutputTokenCount: n(15)},
		{Model: "sonnet", ChatRole: pb.ChatRole_CHAT_ROLE_UNSPECIFIED, RunCount: 1, SpanCount: 1, ModelCallCount: 4, OutputTokenCount: n(4)},
	}
}

func TestRenderUsageGroupsLabelsSpansAndUnresolvedModels(t *testing.T) {
	var out bytes.Buffer
	renderUsageGroups(&out, []pb.RunCostGroupDimension{
		pb.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_STAGE,
		pb.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_MODEL,
	}, usageGroupsFixture(), true)
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("table = %q, want header and 3 rows", out.String())
	}
	for i, want := range [][]string{
		{"STAGE", "MODEL", "SPAN", "CACHE READ", "CACHE WRITE"},
		{"build", "claude-opus-5-5", "parent", "300", "35"},
		{"build", "claude-sonnet-5", "subagent", "50", "15"},
		{"unknown", "sonnet (requested)", "parent", "n/a", "4"},
	} {
		for _, field := range want {
			if !strings.Contains(lines[i], field) {
				t.Errorf("line %d = %q, missing %q", i, lines[i], field)
			}
		}
	}
	if strings.Contains(lines[0], "AGENT") || strings.Contains(lines[0], "CRON") {
		t.Errorf("header %q names a dimension that was not asked for", lines[0])
	}
}

func TestRenderUsageGroupsBlamesAnOldDaemonForMissingGroups(t *testing.T) {
	dims := []pb.RunCostGroupDimension{pb.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_MODEL}
	var withRuns, empty bytes.Buffer
	renderUsageGroups(&withRuns, dims, nil, true)
	renderUsageGroups(&empty, dims, nil, false)
	if !strings.Contains(withRuns.String(), "--by") || strings.Contains(withRuns.String(), "No usage to group") {
		t.Fatalf("runs without groups = %q, want the daemon named as not supporting --by", withRuns.String())
	}
	if !strings.Contains(empty.String(), "No usage to group") {
		t.Fatalf("no runs = %q, want No usage to group", empty.String())
	}
}

func TestValidateCostBackfillRequestRejectsGroupBy(t *testing.T) {
	err := validateCostBackfillRequest(&pb.GetRunCostRequest{
		ShouldBackfill: true,
		GroupBy:        []pb.RunCostGroupDimension{pb.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_MODEL},
	})
	if err == nil {
		t.Fatal("--backfill accepted --by")
	}
}
