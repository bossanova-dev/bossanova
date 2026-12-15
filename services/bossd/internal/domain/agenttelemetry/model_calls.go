package agenttelemetry

// syntheticModel is what Claude Code writes as the model of a message it made
// up locally (an API error, an interrupt notice). No provider served it.
const syntheticModel = "<synthetic>"

// modelCalls folds a transcript's model calls into usage and a resolved
// model. A call with an id is one API message however many lines repeat it,
// and its usage is the last one any of those lines reported. A call without
// an id is its own line.
type modelCalls struct {
	usageByID    map[string]TokenUsage
	lineUsage    TokenUsage
	callsByModel map[string]int64
	modelSeen    map[string]int
	seenCount    int
}

// note records one line of a call and reports whether it starts a new call.
func (c *modelCalls) note(id, model string) bool {
	if id != "" {
		if _, ok := c.usageByID[id]; ok {
			return false
		}
		if c.usageByID == nil {
			c.usageByID = map[string]TokenUsage{}
		}
		c.usageByID[id] = TokenUsage{}
	}
	c.serve(model, 1)
	return true
}

// serve credits model with n calls.
func (c *modelCalls) serve(model string, n int64) {
	if model == "" {
		return
	}
	if c.callsByModel == nil {
		c.callsByModel = map[string]int64{}
		c.modelSeen = map[string]int{}
	}
	c.seenCount++
	c.callsByModel[model] += n
	c.modelSeen[model] = c.seenCount
}

func (c *modelCalls) recordUsage(id string, usage TokenUsage) {
	if id == "" {
		c.lineUsage.Add(usage)
		return
	}
	if c.usageByID == nil {
		c.usageByID = map[string]TokenUsage{}
	}
	c.usageByID[id] = usage
}

func (c *modelCalls) usage() TokenUsage {
	out := c.lineUsage.Clone()
	for _, usage := range c.usageByID {
		out.Add(usage)
	}
	return out
}

// resolvedModel is the model that served the most calls; a tie goes to the
// one seen last.
func (c *modelCalls) resolvedModel() string {
	var best string
	for model, n := range c.callsByModel {
		if best == "" || n > c.callsByModel[best] || (n == c.callsByModel[best] && c.modelSeen[model] > c.modelSeen[best]) {
			best = model
		}
	}
	return best
}
