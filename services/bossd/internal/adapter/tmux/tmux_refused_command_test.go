package tmux

import (
	"context"
	"os/exec"
	"testing"
	"testing/synctest"
)

func TestACommandAntigravityDoesNotKnowYetIsSentAgain_Sessions_AC570701(t *testing.T) {
	const refused, accepted = "testdata/panes/antigravity_unknown_command_real.txt", "testdata/panes/antigravity_idle_after_turn_real.txt"
	for _, tc := range []struct {
		name       string
		command    string
		refusals   int
		stale      int // reads after a send that still show the refusal before it
		slow       int // reads after a send that show the command itself
		wantResent int
		want       SubmitOutcome
	}{
		{name: "known at once", command: "/nosuchcommand 12", wantResent: 0},
		{name: "known once the skills are loaded", command: "/nosuchcommand 12", refusals: 2, wantResent: 2},
		{name: "the old refusal is on screen for a moment", command: "/nosuchcommand 12", refusals: 1, stale: 1, wantResent: 1},
		{name: "drawn late", command: "/nosuchcommand", refusals: 2, slow: 40, wantResent: 2},
		{name: "never known", command: "/nosuchcommand", refusals: 100, wantResent: refusedCommandAttempts - 1, want: OutcomeNotSubmitted},
		{name: "another command's refusal", command: "/boss-repair", refusals: 100, wantResent: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				resent, stale, slow, clears := 0, 0, tc.slow, 0
				c := NewClient(WithCommandFactory(func(ctx context.Context, _ string, args ...string) *exec.Cmd {
					if args[0] == "send-keys" {
						clears++
						return exec.CommandContext(ctx, "true")
					}
					if slow--; slow >= 0 {
						return exec.CommandContext(ctx, "sed", "s/Unknown command: //", refused)
					}
					if resent < tc.refusals || stale > 0 {
						stale--
						return exec.CommandContext(ctx, "cat", refused)
					}
					return exec.CommandContext(ctx, "cat", accepted)
				}))
				err := c.resendRefusedCommand(t.Context(), "boss-test", tc.command, func() error { resent, stale, slow = resent+1, tc.stale, tc.slow; return nil })
				if resent != tc.wantResent {
					t.Errorf("sent again %d times, want %d", resent, tc.wantResent)
				}
				// Also after giving up, so the next message starts in an empty box.
				wantClears := tc.wantResent
				if tc.want != 0 {
					wantClears++
				}
				if clears != wantClears {
					t.Errorf("cleared the box %d times, want %d", clears, wantClears)
				}
				if tc.want == 0 && err != nil {
					t.Errorf("err = %v, want none", err)
				} else if tc.want != 0 && OutcomeOf(err) != tc.want {
					t.Errorf("err = %v, want %v", err, tc.want)
				}
			})
		})
	}
}
