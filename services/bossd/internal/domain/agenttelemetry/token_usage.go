package agenttelemetry

// TokenUsage is the token kinds a transcript reported. A nil kind was never
// reported, which is not the same as a reported zero. InputTokenCount is
// uncached input: cache reads and cache writes are their own kinds, so the
// five kinds never double-count one token.
type TokenUsage struct {
	InputTokenCount         *int64
	CacheReadTokenCount     *int64
	CacheCreationTokenCount *int64
	OutputTokenCount        *int64
	ReasoningTokenCount     *int64
}

// TokenKind names one TokenUsage field for loops that treat every kind alike.
type TokenKind struct {
	Name  string
	Count *int64
}

// ReportsInputSide is whether any of uncached input, cache read or cache
// write was reported.
func (u TokenUsage) ReportsInputSide() bool {
	return u.InputTokenCount != nil || u.CacheReadTokenCount != nil || u.CacheCreationTokenCount != nil
}

// Kinds lists the five kinds in a fixed order.
func (u TokenUsage) Kinds() [5]TokenKind {
	return [5]TokenKind{
		{"input_token_count", u.InputTokenCount},
		{"cache_read_token_count", u.CacheReadTokenCount},
		{"cache_creation_token_count", u.CacheCreationTokenCount},
		{"output_token_count", u.OutputTokenCount},
		{"reasoning_token_count", u.ReasoningTokenCount},
	}
}

func (u *TokenUsage) fields() [5]**int64 {
	return [5]**int64{&u.InputTokenCount, &u.CacheReadTokenCount, &u.CacheCreationTokenCount, &u.OutputTokenCount, &u.ReasoningTokenCount}
}

// Add folds other into u. A kind stays nil only when neither side reported it.
func (u *TokenUsage) Add(other TokenUsage) {
	dst, src := u.fields(), other.fields()
	for i := range dst {
		if *src[i] != nil {
			addPtr(dst[i], **src[i])
		}
	}
}

// Minus is u less other, kind by kind, floored at zero. It splits a run's
// whole-tree usage into the parent's own share; a kind u never reported stays
// nil.
func (u TokenUsage) Minus(other TokenUsage) TokenUsage {
	out := TokenUsage{}
	dst, left, right := out.fields(), u.fields(), other.fields()
	for i := range dst {
		if *left[i] == nil {
			continue
		}
		v := **left[i]
		if *right[i] != nil {
			v -= **right[i]
		}
		*dst[i] = int64Ptr(max(v, 0))
	}
	return out
}

// Clone copies every reported kind so the result shares no pointer with u.
func (u TokenUsage) Clone() TokenUsage {
	var out TokenUsage
	out.Add(u)
	return out
}
