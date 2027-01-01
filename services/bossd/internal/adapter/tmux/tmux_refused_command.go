package tmux

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const (
	// antigravityRefusal opens what agy writes into its empty input box when it
	// does not know a slash command
	// (testdata/panes/antigravity_unknown_command_real.txt).
	antigravityRefusal = "Unknown command: "

	refusedCommandAttempts = 6
	refusedCommandWait     = time.Second
	// A confirmed send can be ahead of the refusal, and on a busy computer even
	// of the command: agy has then not drawn it yet.
	refusalDrawWait = time.Second
	commandDrawWait = 5 * time.Second
	refusalDrawTick = 50 * time.Millisecond
)

// SendMessageWithHooks is SendMessageWithModal with the caller's SendHooks
// bound to this one delivery.
func (c *Client) SendMessageWithHooks(ctx context.Context, sessionName, text string, submit bool, readyMarker string, detector ModalDetector, hooks SendHooks) error {
	send := func(hooks SendHooks) error {
		return c.sendMessageWithDeliveryHooks(ctx, sessionName, text, submit, readyMarker, detector, hooks)
	}
	err := send(hooks)
	if err != nil || !submit || readyMarker != antigravityReadyMarker {
		return err
	}
	return c.resendRefusedCommand(ctx, sessionName, text, func() error {
		// The claim is made, and the box holds only agy's refusal.
		hooks.BeforeTyping, hooks.RequiresFreeComposer = nil, false
		return send(hooks)
	})
}

// resendRefusedCommand sends a slash command again while agy refuses it. agy
// takes input before it has loaded the installed skills, two seconds before on a
// busy computer, and a command sent in between leaves the box as an accepted
// one does.
func (c *Client) resendRefusedCommand(ctx context.Context, sessionName, text string, resend func() error) error {
	// agy refuses an unknown command only in a message of one line. With more
	// lines it goes to the model as a prompt, so there is nothing to send again
	// (agy 1.6.7).
	command, _, _ := strings.Cut(strings.TrimSpace(text), " ")
	if !strings.HasPrefix(command, "/") || strings.ContainsAny(command, "\r\n") {
		return nil
	}
	for attempt := 1; ; attempt++ {
		if !c.awaitRefusal(ctx, sessionName, command) {
			return nil
		}
		select {
		case <-ctx.Done():
			return classifySubmit(OutcomeUnconfirmed, ctx.Err())
		case <-time.After(refusedCommandWait):
		}
		switch text, isRead := c.composerText(ctx, sessionName); {
		case isRead && text == antigravityRefusal+command:
		case isRead && text == "":
			// The refusal was the last attempt's, still on screen: agy took this one.
			return nil
		default:
			// Someone typed there meanwhile, and clearing would erase it.
			return classifySubmit(OutcomeUnconfirmed, fmt.Errorf("the agent in tmux session %q did not know the command %s at first, and its input box changed since", sessionName, command))
		}
		// agy can keep the refused text in the box, hidden behind its message.
		if err := c.clearComposer(ctx, sessionName); err != nil {
			return classifySubmit(OutcomeNotSubmitted, fmt.Errorf("the agent in tmux session %q does not know the command %s; %w: %w", sessionName, command, withdrawFailed, err))
		}
		if attempt == refusedCommandAttempts {
			return classifySubmit(OutcomeNotSubmitted, fmt.Errorf("the agent in tmux session %q does not know the command %s; %w", sessionName, command, withdrawn))
		}
		if err := resend(); err != nil {
			return err
		}
	}
}

// awaitRefusal reports whether agy refused command. It waits longer while the box
// holds text, as agy may still be drawing the command. The send was confirmed, so
// a pane that cannot be read says nothing against it.
func (c *Client) awaitRefusal(ctx context.Context, sessionName, command string) bool {
	for start := time.Now(); ; {
		text, isRead := c.composerText(ctx, sessionName)
		if isRead && text == antigravityRefusal+command {
			return true
		}
		wait := refusalDrawWait
		if isRead && text != "" {
			wait = commandDrawWait
		}
		if time.Since(start) >= wait {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(refusalDrawTick):
		}
	}
}

// composerText is what the input box shows, and false when no box is drawn.
func (c *Client) composerText(ctx context.Context, sessionName string) (string, bool) {
	pane, err := c.CapturePane(ctx, sessionName)
	if err != nil {
		return "", false
	}
	rows := strings.Split(pane, "\n")
	marker := composerMarkerIdx(rows)
	if marker == -1 {
		return "", false
	}
	return composerContent(strings.TrimSpace(rows[marker]))
}
