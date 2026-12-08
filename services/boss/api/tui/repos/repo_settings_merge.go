package repos

import "github.com/recurser/bossalib/models"

// mergeStrategies is the cycle order for the merge strategy setting, sourced
// from the canonical models.MergeStrategies() ordering rather than duplicating
// bare string literals.
var mergeStrategies = mergeStrategyStrings()

// mergeStrategyStrings renders the canonical models.MergeStrategy cycle order as
// wire strings for the pb.Repo.merge_strategy field the TUI reads/writes.
func mergeStrategyStrings() []string {
	ms := models.MergeStrategies()
	out := make([]string, len(ms))
	for i, s := range ms {
		out[i] = string(s)
	}
	return out
}

// mergeStrategyLabel returns a human-readable label for a merge strategy.
func mergeStrategyLabel(s string) string {
	switch s {
	case "rebase":
		return "Rebase"
	case "squash":
		return "Squash"
	default:
		return "Merge commit"
	}
}
