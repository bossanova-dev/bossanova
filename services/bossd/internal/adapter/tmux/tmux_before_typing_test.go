package tmux

import (
	"context"
	"errors"
	"testing"
)

func TestBeforeTypingRunsOnlyOnAPaneThatCanTakeTheMessage(t *testing.T) {
	errWithdrawn := errors.New("withdrawn")
	tests := []struct {
		name       string
		pane       string
		submit     bool
		modal      bool
		hookErr    error
		wantCalled bool
		wantTyped  bool
		want       SubmitOutcome
	}{
		{name: "menu on screen", pane: settleFrame("", ""), submit: true, modal: true, want: OutcomeBlockedByModal},
		{name: "draft in the composer", pane: settleFrame("", "\x1b[31msomeone's draft\x1b[0m"), submit: true, want: OutcomeComposerOccupied},
		{name: "ready pane", pane: settleFrame("", ""), wantCalled: true, wantTyped: true, want: OutcomeSubmitted},
		{name: "hook refuses", pane: settleFrame("", ""), submit: true, hookErr: errWithdrawn, wantCalled: true, want: OutcomeUnclassified},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake := &sendPlanRecordingFactory{capturePaneOutputs: []string{tc.pane}, styledCapture: tc.pane}
			c := NewClient(WithCommandFactory(fake.factory))
			typed := func() bool { return callIndex(fake.callsCopy(), "paste-buffer", "") != -1 }
			called := false
			// The ready pane gets a prefill, which stops before Enter, so it need
			// not play an agent that takes the message.
			err := c.SendMessageWithHooks(context.Background(), "boss-test-hook", "hello there", tc.submit, sendPlanReadyMarker,
				func(context.Context, []byte) (bool, error) { return tc.modal, nil },
				SendHooks{BeforeTyping: func() error {
					called = true
					if typed() {
						t.Error("the message was typed before the hook ran")
					}
					return tc.hookErr
				}})
			if got := OutcomeOf(err); got != tc.want {
				t.Fatalf("outcome = %v (%v), want %v", got, err, tc.want)
			}
			if tc.hookErr != nil && !errors.Is(err, tc.hookErr) {
				t.Fatalf("err = %v, want the hook's own", err)
			}
			if called != tc.wantCalled || typed() != tc.wantTyped {
				t.Fatalf("hook called = %v, typed = %v; want %v, %v", called, typed(), tc.wantCalled, tc.wantTyped)
			}
		})
	}
}
