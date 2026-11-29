package tmux

import (
	"slices"
	"time"
)

// WithStartTypedDrawWaits overrides the session-start and fresh-pane
// typed-draw wait schedule for Claude composers. It exists so tests driving a
// fake pane that never draws can shorten the production 5s/10s/25s schedule
// without changing the multi-attempt draw semantics.
//
// An empty schedule, or one containing any non-positive entry, is ignored and
// leaves the existing (or production) schedule in place, matching how
// WithPasteSettleWait ignores non-positive durations.
func WithStartTypedDrawWaits(waits ...time.Duration) Option {
	if len(waits) == 0 {
		return func(*Client) {}
	}
	for _, w := range waits {
		if w <= 0 {
			return func(*Client) {}
		}
	}
	copied := slices.Clone(waits)
	return func(c *Client) {
		c.startTypedDrawSchedule = slices.Clone(copied)
	}
}

// A Claude pane that has just drawn its composer can still be loading, and
// keys sent then are read late: the typed line and its Enter arrive in one read,
// which Claude treats as a paste, so the Enter becomes a newline and the next
// Enter is eaten too. Some typed lines are dropped outright. Measured on Claude
// Code 2.1.302 under load, a typed line took up to ~3s to draw. Session start
// therefore waits for the line to draw before Enter. Escalating windows give
// a slow composer time to read its keys without restarting a growing draw.
// An established chat is already reading its input, so it gets the paste
// settle bound and one attempt, which keeps its tail inside the relay
// reservation (TestEstablishedSendTailFitsRelayReservation).
func (c *Client) startTypedDrawWaits() []time.Duration {
	if c != nil && len(c.startTypedDrawSchedule) > 0 {
		return slices.Clone(c.startTypedDrawSchedule)
	}
	return []time.Duration{5 * time.Second, 10 * time.Second, 25 * time.Second}
}

func typedDrawBudget(opts sendPlanOpts) time.Duration {
	var total time.Duration
	for _, wait := range opts.typedDrawWaits {
		total += wait
	}
	return total
}
