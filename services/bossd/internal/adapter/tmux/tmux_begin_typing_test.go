package tmux

import (
	"context"
	"os/exec"
	"testing"
	"testing/synctest"
	"time"
)

func TestSend_FinishesWhatItBeganToType_Chat_AC534614(t *testing.T) {
	const allowed = messageTypingReserve + 100*time.Millisecond
	for name, giveUp := range map[string]func(ctx context.Context, cancel func()){
		"when its caller's deadline passes": func(ctx context.Context, _ func()) { <-ctx.Done() },
		"when its caller goes away":         func(_ context.Context, cancel func()) { cancel() },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), allowed)
				defer cancel()
				pane := &composerPane{}
				c := NewClient(WithCommandFactory(func(cmdCtx context.Context, name string, args ...string) *exec.Cmd {
					cmd := pane.factory(cmdCtx, name, args...)
					if pane.held != "" {
						giveUp(ctx, cancel)
					}
					return cmd
				}))
				err := c.SendMessageWithHooks(ctx, "boss-test", "hello there", true, codexReadyMarker, nil, SendHooks{})
				if err != nil || pane.enters != 1 || pane.held != "" {
					t.Fatalf("send = %v, %d Enters, %q left unsent; want it submitted once", err, pane.enters, pane.held)
				}
				if ctx.Err() == nil {
					t.Fatal("the caller was still waiting, so this proves nothing")
				}
			})
		})
	}
}

func TestSend_TypesNothingWithTooLittleTimeLeft_Chat_AC534614(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), messageTypingReserve-time.Second)
		defer cancel()
		pane, hasClaimed := &composerPane{}, false
		err := NewClient(WithCommandFactory(pane.factory)).SendMessageWithHooks(ctx, "boss-test", "hello there", true, codexReadyMarker, nil, SendHooks{BeforeTyping: func() error { hasClaimed = true; return nil }})
		if OutcomeOf(err) != OutcomeNotSubmitted || len(pane.submitSteps()) != 0 || hasClaimed {
			t.Fatalf("send = %v, keys %v, claimed %v; want it refused with nothing typed", err, pane.submitSteps(), hasClaimed)
		}
	})
}

// A relayed send has 25 seconds to start typing, and its sender is told that it
// failed after 30.
func TestSend_IsAnsweredBeforeTheRelayGivesUp_Chat_AC534614(t *testing.T) {
	const relayBudget, relayWait = 25 * time.Second, 30 * time.Second
	if last := relayBudget - messageTypingReserve + messageTypingBudget; last >= relayWait {
		t.Fatalf("a send may be typed for %s, and its sender waits %s", last, relayWait)
	}
}

// A slow host may need longer than the budget, and a sender with no deadline of
// its own has nobody waiting for an early answer.
func TestSend_WithNoDeadlineIsGivenNone_Chat_AC534614(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pane := &composerPane{}
		c := NewClient(WithCommandFactory(func(cmdCtx context.Context, name string, args ...string) *exec.Cmd {
			wasEmpty := pane.held == ""
			cmd := pane.factory(cmdCtx, name, args...)
			if wasEmpty && pane.held != "" {
				time.Sleep(messageTypingBudget + time.Second)
			}
			return cmd
		}))
		err := c.SendMessageWithHooks(t.Context(), "boss-test", "hello there", true, codexReadyMarker, nil, SendHooks{})
		if err != nil || pane.enters != 1 || pane.held != "" {
			t.Fatalf("send = %v, %d Enters, %q left unsent; want it submitted once", err, pane.enters, pane.held)
		}
	})
}
