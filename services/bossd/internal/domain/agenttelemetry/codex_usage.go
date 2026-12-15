package agenttelemetry

// codexTokenCount is one Codex usage report. CacheWriteInputTokens is nil
// when the event has no cache-write key, which reads as not reported rather
// than as zero.
type codexTokenCount struct {
	InputTokens           int64           `json:"input_tokens"`
	CachedInputTokens     int64           `json:"cached_input_tokens"`
	CacheWriteInputTokens *int64          `json:"cache_write_input_tokens"`
	OutputTokens          int64           `json:"output_tokens"`
	ReasoningTokens       int64           `json:"reasoning_tokens"`
	ReasoningOutputTokens int64           `json:"reasoning_output_tokens"`
	TotalTokens           int64           `json:"total_tokens"`
	Info                  *codexTokenInfo `json:"info"`
}

type codexTokenInfo struct {
	LastTokenUsage  *codexTokenCount `json:"last_token_usage"`
	TotalTokenUsage *codexTokenCount `json:"total_token_usage"`
}

func (tc codexTokenCount) bestUsage() (codexTokenCount, bool) {
	if usage, ok := tc.cumulativeUsage(); ok {
		return usage, true
	}
	if tc.Info != nil && tc.Info.LastTokenUsage != nil {
		return *tc.Info.LastTokenUsage, false
	}
	return tc, false
}

func (tc codexTokenCount) cumulativeUsage() (codexTokenCount, bool) {
	if tc.Info != nil && tc.Info.TotalTokenUsage != nil {
		return *tc.Info.TotalTokenUsage, true
	}
	return codexTokenCount{}, false
}

// newOutputTokens is the output this token_count event reports as new, over
// the usage bestUsage picks. When that is a cumulative total, it is the
// growth of the total over prev (the previous cumulative usage seen, nil for
// none): Codex re-emits a token_count whose last_token_usage is the previous
// turn's while the total stays put, and that repeat is not new output.
// Otherwise it is the per-turn usage's output.
func (tc codexTokenCount) newOutputTokens(prev *codexTokenCount) int64 {
	usage, cumulative := tc.bestUsage()
	if cumulative && prev != nil {
		return usage.growthOver(*prev).OutputTokens
	}
	return usage.OutputTokens
}

func (tc codexTokenCount) hasUsage() bool {
	return tc.InputTokens != 0 ||
		tc.CachedInputTokens != 0 ||
		tc.OutputTokens != 0 ||
		tc.ReasoningTokens != 0 ||
		tc.ReasoningOutputTokens != 0 ||
		tc.TotalTokens != 0
}

// growthOver is how much the cumulative total tc grew past base. A total
// that restarted (a later rollout file carries the earlier file's total as
// its base) is all new. Restart is decided once for the whole total, so every
// kind, and the output time, agree on it.
func (tc codexTokenCount) growthOver(base codexTokenCount) codexTokenCount {
	if tc.restartedFrom(base) {
		return tc
	}
	out := codexTokenCount{
		InputTokens:           tc.InputTokens - base.InputTokens,
		CachedInputTokens:     tc.CachedInputTokens - base.CachedInputTokens,
		OutputTokens:          tc.OutputTokens - base.OutputTokens,
		ReasoningOutputTokens: tc.reasoningTokens() - base.reasoningTokens(),
	}
	if tc.CacheWriteInputTokens != nil {
		out.CacheWriteInputTokens = int64Ptr(*tc.CacheWriteInputTokens - derefInt64(base.CacheWriteInputTokens))
	}
	return out
}

// restartedFrom reports whether tc started over rather than grew from base.
// A cumulative total never shrinks, so any kind below base's is a restart.
func (tc codexTokenCount) restartedFrom(base codexTokenCount) bool {
	cacheWriteFell := tc.CacheWriteInputTokens != nil && base.CacheWriteInputTokens != nil &&
		*tc.CacheWriteInputTokens < *base.CacheWriteInputTokens
	return cacheWriteFell ||
		tc.InputTokens < base.InputTokens ||
		tc.CachedInputTokens < base.CachedInputTokens ||
		tc.OutputTokens < base.OutputTokens ||
		tc.reasoningTokens() < base.reasoningTokens() ||
		tc.TotalTokens < base.TotalTokens
}

// tokenUsage maps Codex usage onto the shared kinds. Codex input_tokens
// includes the cached and cache-written prompt tokens, so uncached input is
// what remains after both.
func (tc codexTokenCount) tokenUsage() TokenUsage {
	var cacheCreation *int64
	if tc.CacheWriteInputTokens != nil {
		cacheCreation = int64Ptr(*tc.CacheWriteInputTokens)
	}
	return TokenUsage{
		InputTokenCount:         int64Ptr(max(tc.InputTokens-tc.CachedInputTokens-derefInt64(tc.CacheWriteInputTokens), 0)),
		CacheReadTokenCount:     int64Ptr(tc.CachedInputTokens),
		CacheCreationTokenCount: cacheCreation,
		OutputTokenCount:        int64Ptr(tc.OutputTokens),
		ReasoningTokenCount:     int64Ptr(tc.reasoningTokens()),
	}
}

func (tc codexTokenCount) reasoningTokens() int64 {
	if tc.ReasoningOutputTokens != 0 {
		return tc.ReasoningOutputTokens
	}
	return tc.ReasoningTokens
}

func derefInt64(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}
