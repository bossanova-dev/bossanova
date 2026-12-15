package server

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/domain/agenttelemetry"
)

func usage(input, cacheRead, cacheCreation, output int64) agenttelemetry.TokenUsage {
	return agenttelemetry.TokenUsage{
		InputTokenCount:         &input,
		CacheReadTokenCount:     &cacheRead,
		CacheCreationTokenCount: &cacheCreation,
		OutputTokenCount:        &output,
	}
}

// groupingRuns is a build run on opus with one sonnet subagent, and a verify
// run whose transcript named no model.
func groupingRuns() []domain.AgentRun {
	started := time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC)
	stopped := started.Add(10 * time.Minute)
	return []domain.AgentRun{
		{
			ID: "build", AgentName: "claude", Model: "opus[1m]", ResolvedModel: "claude-opus-5-5",
			ChatRole: domain.AgentChatRoleBuild, CronJobName: "bs-build",
			StartedAt: started, StoppedAt: &stopped, StopReason: domain.AgentRunStopClean,
			ParentModelCallCount: 3, ChildModelCallCount: 2,
			// Whole tree: the parent's 3/300/50/35 plus the child's.
			TokenUsage: usage(10, 350, 70, 50),
			Children: []domain.AgentRunChild{{
				AgentSessionID: "agent-x", SpawnDepth: 1, StartedAt: started.Add(time.Minute),
				Model: "claude-sonnet-5", ModelCallCount: 2, TokenUsage: usage(7, 50, 20, 15),
			}},
		},
		{
			ID: "verify", AgentName: "claude", Model: "sonnet",
			ChatRole:  domain.AgentChatRoleVerify,
			StartedAt: started, StoppedAt: &stopped, StopReason: domain.AgentRunStopClean,
			ParentModelCallCount: 4,
			TokenUsage:           usage(1, 2, 3, 4),
		},
	}
}

type wantGroup struct {
	model      string
	isResolved bool
	role       bossanovav1.ChatRole
	isSubagent bool
	calls      int64
	usage      [4]int64
}

func checkGroups(t *testing.T, got []*bossanovav1.RunCostUsageGroup, want []wantGroup) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("groups = %d (%v), want %d", len(got), got, len(want))
	}
	for i, w := range want {
		g := got[i]
		if g.GetModel() != w.model || g.GetIsModelResolved() != w.isResolved || g.GetChatRole() != w.role ||
			g.GetIsSubagent() != w.isSubagent || g.GetModelCallCount() != w.calls {
			t.Errorf("group %d key = %q resolved %v role %s subagent %v calls %d, want %+v",
				i, g.GetModel(), g.GetIsModelResolved(), g.GetChatRole(), g.GetIsSubagent(), g.GetModelCallCount(), w)
		}
		gotUsage := [4]int64{g.GetInputTokenCount(), g.GetCacheReadTokenCount(), g.GetCacheCreationTokenCount(), g.GetOutputTokenCount()}
		if gotUsage != w.usage {
			t.Errorf("group %d (%s) tokens = %v, want %v", i, g.GetModel(), gotUsage, w.usage)
		}
	}
}

func TestGroupRunUsageByModelSplitsParentAndSubagent(t *testing.T) {
	got := groupRunUsage(groupingRuns(), []bossanovav1.RunCostGroupDimension{
		bossanovav1.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_MODEL,
	})
	checkGroups(t, got, []wantGroup{
		{model: "claude-opus-5-5", isResolved: true, calls: 3, usage: [4]int64{3, 300, 50, 35}},
		{model: "claude-sonnet-5", isResolved: true, isSubagent: true, calls: 2, usage: [4]int64{7, 50, 20, 15}},
		{model: "sonnet", calls: 4, usage: [4]int64{1, 2, 3, 4}},
	})
}

func TestGroupRunUsageByStageKeepsSubagentsApart(t *testing.T) {
	got := groupRunUsage(groupingRuns(), []bossanovav1.RunCostGroupDimension{
		bossanovav1.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_STAGE,
	})
	checkGroups(t, got, []wantGroup{
		{role: bossanovav1.ChatRole_CHAT_ROLE_BUILD, calls: 3, usage: [4]int64{3, 300, 50, 35}},
		{role: bossanovav1.ChatRole_CHAT_ROLE_BUILD, isSubagent: true, calls: 2, usage: [4]int64{7, 50, 20, 15}},
		{role: bossanovav1.ChatRole_CHAT_ROLE_VERIFY, calls: 4, usage: [4]int64{1, 2, 3, 4}},
	})
	if got[0].GetModel() != "" || got[0].GetCronJobName() != "" {
		t.Errorf("stage-only group carries model %q cron %q, want both empty", got[0].GetModel(), got[0].GetCronJobName())
	}
}

func TestGetRunCostGroupsOnlyWhenAsked(t *testing.T) {
	srv := &Server{agentRuns: &fakeAgentRunStore{runs: groupingRuns()}}
	plain, err := srv.GetRunCost(context.Background(), connect.NewRequest(&bossanovav1.GetRunCostRequest{}))
	if err != nil {
		t.Fatalf("GetRunCost: %v", err)
	}
	if len(plain.Msg.GetUsageGroups()) != 0 {
		t.Fatalf("usage groups without group_by = %v, want none", plain.Msg.GetUsageGroups())
	}
	if run := plain.Msg.GetRuns()[0]; run.GetResolvedModel() != "claude-opus-5-5" || run.GetCacheReadTokenCount() != 350 ||
		run.GetChatRole() != bossanovav1.ChatRole_CHAT_ROLE_BUILD || run.GetCronJobName() != "bs-build" {
		t.Fatalf("run = resolved %q cache read %d role %s cron %q, want claude-opus-5-5/350/build/bs-build",
			run.GetResolvedModel(), run.GetCacheReadTokenCount(), run.GetChatRole(), run.GetCronJobName())
	}
	_, err = srv.GetRunCost(context.Background(), connect.NewRequest(&bossanovav1.GetRunCostRequest{
		GroupBy: []bossanovav1.RunCostGroupDimension{bossanovav1.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_UNSPECIFIED},
	}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("unspecified dimension error = %v, want InvalidArgument", err)
	}
}

func TestGetRunCostBackfillRejectsGroupBy(t *testing.T) {
	store := &fakeAgentRunStore{}
	srv := &Server{agentRuns: store}
	_, err := srv.GetRunCost(context.Background(), connect.NewRequest(&bossanovav1.GetRunCostRequest{
		ShouldBackfill: true,
		GroupBy:        []bossanovav1.RunCostGroupDimension{bossanovav1.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_MODEL},
	}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("backfill with group_by error = %v, want InvalidArgument", err)
	}
	if store.backfilled {
		t.Fatal("Backfill ran for a request it rejects")
	}
}
