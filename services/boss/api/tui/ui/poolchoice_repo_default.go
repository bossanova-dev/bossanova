package ui

// The subagent rows of a new session in a repo that has a default subagent pool.
// The daemon applies that pool when the create request leaves subagent_pool
// unset and honours an explicit empty value as "the main agent's own pool". So
// the default row reads "Repo default (...)" and carries nothing, and the
// explicit empty choice gets a row of its own.

import (
	"slices"

	"github.com/recurser/bossalib/agentcred"
	"github.com/recurser/bossalib/models"
)

const (
	poolLabelRepoDefaultPrefix = "Repo default ("
	// poolLabelCompanionAnthropic is the explicit Anthropic row of a companion
	// agent in a repo with a default pool, where "(default)" would mislead.
	poolLabelCompanionAnthropic = "Anthropic"
)

// repoDefaultApplies reports whether a repo's default subagent pool is one the
// session would actually get: a pool this daemon has, other than the main
// agent's own, which the daemon never applies.
func repoDefaultApplies(pools []agentcred.PoolSummary, mainPool, repoDefault string) bool {
	if repoDefault == "" || repoDefault == models.AnthropicPool || repoDefault == mainPool {
		return false
	}
	return slices.ContainsFunc(pools, func(p agentcred.PoolSummary) bool { return p.Name == repoDefault })
}

// withRepoDefaultLead puts the default row in front of the alphabetical rest.
// Without a repo default that is the row that carries nothing, labelled
// sameLabel. With one, it is "Repo default (...)" carrying nothing, followed by
// an explicit row for the empty value, and the default's own pool row is left
// out because the first row already means it.
func withRepoDefaultLead(rest []PoolOption, pools []agentcred.PoolSummary, mainPool, repoDefault, sameLabel string) []PoolOption {
	if !repoDefaultApplies(pools, mainPool, repoDefault) {
		sortPoolOptions(rest)
		return append([]PoolOption{{Inherit: true, Label: sameLabel}}, rest...)
	}
	rest = slices.DeleteFunc(rest, func(o PoolOption) bool { return o.Value == repoDefault })
	explicit := PoolOption{Label: sameLabel}
	if sameLabel == poolLabelCompanionDefault {
		explicit.Label = poolLabelCompanionAnthropic
	}
	sortPoolOptions(rest)
	return append([]PoolOption{{Inherit: true, Label: poolLabelRepoDefaultPrefix + repoDefault + ")"}, explicit}, rest...)
}
