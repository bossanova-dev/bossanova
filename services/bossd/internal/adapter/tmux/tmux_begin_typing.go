package tmux

import (
	"context"
	"errors"
	"time"
)

const (
	// messageTypingReserve is what a message needs from its first key to a
	// confirmed submit, with one retry.
	messageTypingReserve = freshPaneSubmitReserve
	// messageTypingBudget bounds a message once its first key is sent, for a
	// sender that has a deadline. One that allows 25 seconds and is relayed for
	// 30 still gets its answer when typing starts at the last moment the reserve
	// allows.
	messageTypingBudget = 12 * time.Second
)

var errNoTimeToType = errors.New("too little time was left to send the message, so nothing was typed")

// beginTyping is the last check before the payload touches the pane. An error
// means nothing was typed.
//
// A message is then typed on the context it returns, which the caller's
// deadline or cancellation no longer ends: a send cut off between the payload
// and Enter leaves the text in the composer, where it blocks every later one.
func (c *Client) beginTyping(ctx context.Context, sessionName string, opts sendPlanOpts) (context.Context, context.CancelFunc, error) {
	check := c.refuseOccupiedComposer
	if opts.requiresFreeComposer {
		check = func(ctx context.Context, sessionName string, opts sendPlanOpts) error {
			return c.CheckFreeComposer(ctx, sessionName, opts.readyMarker, opts.modalDetector)
		}
	}
	if err := check(ctx, sessionName, opts); err != nil {
		return nil, nil, err
	}
	end := opts.freshPaneDeadline
	if deadline, hasDeadline := ctx.Deadline(); hasDeadline && opts.typingBudget > 0 {
		if time.Until(deadline) < messageTypingReserve {
			return nil, nil, classifySubmit(OutcomeNotSubmitted, errNoTimeToType)
		}
		if budget := time.Now().Add(opts.typingBudget); budget.After(deadline) {
			deadline = budget
		}
		if end.IsZero() || deadline.Before(end) {
			end = deadline
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if opts.beforeTyping != nil {
		if err := opts.beforeTyping(); err != nil {
			return nil, nil, err
		}
	}
	if opts.typingBudget <= 0 {
		return ctx, func() {}, nil
	}
	if end.IsZero() {
		return context.WithoutCancel(ctx), func() {}, nil
	}
	typingCtx, cancel := context.WithDeadline(context.WithoutCancel(ctx), end)
	return typingCtx, cancel, nil
}
