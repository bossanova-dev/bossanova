package server

import (
	"cmp"
	"fmt"
	"slices"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/domain/agenttelemetry"
)

// usageSpan is one model-serving slice of a run: the run's own calls, or one
// subagent's.
type usageSpan struct {
	isSubagent      bool
	model           string
	isModelResolved bool
	modelCallCount  int64
	usage           agenttelemetry.TokenUsage
}

// runUsageSpans splits a run into its own span and one span per child. A
// run's recorded usage covers the whole tree, so its own share is what is
// left after every child's.
func runUsageSpans(run domain.AgentRun) []usageSpan {
	var childUsage agenttelemetry.TokenUsage
	spans := make([]usageSpan, 0, 1+len(run.Children))
	for _, child := range run.Children {
		childUsage.Add(child.TokenUsage)
		spans = append(spans, usageSpan{
			isSubagent:      true,
			model:           child.Model,
			isModelResolved: child.Model != "",
			modelCallCount:  child.ModelCallCount,
			usage:           child.TokenUsage,
		})
	}
	parent := usageSpan{
		model:           run.ResolvedModel,
		isModelResolved: run.ResolvedModel != "",
		modelCallCount:  run.ParentModelCallCount,
		usage:           run.Minus(childUsage),
	}
	if !parent.isModelResolved {
		parent.model = run.Model
	}
	return append([]usageSpan{parent}, spans...)
}

// usageGroupKey holds the key fields group_by named; the rest stay zero so
// spans that differ only there share a group.
type usageGroupKey struct {
	model           string
	isModelResolved bool
	chatRole        domain.AgentChatRole
	cronJobName     string
	agentName       string
	isSubagent      bool
}

func validateRunCostGroupBy(dims []bossanovav1.RunCostGroupDimension) error {
	for _, dim := range dims {
		switch dim {
		case bossanovav1.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_MODEL,
			bossanovav1.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_STAGE,
			bossanovav1.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_CRON_JOB,
			bossanovav1.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_AGENT:
		default:
			return fmt.Errorf("unsupported group_by dimension %s", dim)
		}
	}
	return nil
}

func usageKey(run domain.AgentRun, span usageSpan, dims []bossanovav1.RunCostGroupDimension) usageGroupKey {
	key := usageGroupKey{isSubagent: span.isSubagent}
	for _, dim := range dims {
		switch dim {
		case bossanovav1.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_MODEL:
			key.model, key.isModelResolved = span.model, span.isModelResolved
		case bossanovav1.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_STAGE:
			key.chatRole = run.ChatRole
		case bossanovav1.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_CRON_JOB:
			key.cronJobName = run.CronJobName
		case bossanovav1.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_AGENT:
			key.agentName = run.AgentName
		case bossanovav1.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_UNSPECIFIED:
		}
	}
	return key
}

type usageGroup struct {
	key            usageGroupKey
	runIDs         map[string]struct{}
	spanCount      int64
	modelCallCount int64
	usage          agenttelemetry.TokenUsage
}

// groupRunUsage sums every run's spans by the requested dimensions, always
// keeping parent and subagent spans apart. It returns nil when dims is empty.
func groupRunUsage(runs []domain.AgentRun, dims []bossanovav1.RunCostGroupDimension) []*bossanovav1.RunCostUsageGroup {
	if len(dims) == 0 {
		return nil
	}
	groups := map[usageGroupKey]*usageGroup{}
	for _, run := range runs {
		for _, span := range runUsageSpans(run) {
			key := usageKey(run, span, dims)
			group := groups[key]
			if group == nil {
				group = &usageGroup{key: key, runIDs: map[string]struct{}{}}
				groups[key] = group
			}
			group.runIDs[run.ID] = struct{}{}
			group.spanCount++
			group.modelCallCount += span.modelCallCount
			group.usage.Add(span.usage)
		}
	}
	out := make([]*bossanovav1.RunCostUsageGroup, 0, len(groups))
	for _, group := range groups {
		out = append(out, usageGroupToProto(group))
	}
	slices.SortFunc(out, compareUsageGroups)
	return out
}

func usageGroupToProto(group *usageGroup) *bossanovav1.RunCostUsageGroup {
	return &bossanovav1.RunCostUsageGroup{
		Model:                   group.key.model,
		IsModelResolved:         group.key.isModelResolved,
		ChatRole:                AgentChatRoleToProto(group.key.chatRole),
		CronJobName:             group.key.cronJobName,
		AgentName:               group.key.agentName,
		IsSubagent:              group.key.isSubagent,
		RunCount:                int64(len(group.runIDs)),
		SpanCount:               group.spanCount,
		ModelCallCount:          group.modelCallCount,
		InputTokenCount:         group.usage.InputTokenCount,
		CacheReadTokenCount:     group.usage.CacheReadTokenCount,
		CacheCreationTokenCount: group.usage.CacheCreationTokenCount,
		OutputTokenCount:        group.usage.OutputTokenCount,
		ReasoningTokenCount:     group.usage.ReasoningTokenCount,
	}
}

// compareUsageGroups orders groups by key so two calls print the same table.
func compareUsageGroups(a, b *bossanovav1.RunCostUsageGroup) int {
	return cmp.Or(
		cmp.Compare(a.GetAgentName(), b.GetAgentName()),
		cmp.Compare(a.GetChatRole(), b.GetChatRole()),
		cmp.Compare(a.GetCronJobName(), b.GetCronJobName()),
		cmp.Compare(a.GetModel(), b.GetModel()),
		compareBool(a.GetIsModelResolved(), b.GetIsModelResolved()),
		compareBool(a.GetIsSubagent(), b.GetIsSubagent()),
	)
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case !a:
		return -1
	default:
		return 1
	}
}
