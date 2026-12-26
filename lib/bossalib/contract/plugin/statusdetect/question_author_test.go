package statusdetect

import (
	"strings"
	"testing"
)

const (
	paneRule       = "────────────────────────────────────────────────────────────────\n"
	paneStatusline = "  so-apps Opus 5.6 23% remaining\n  ⏵⏵ bypass permissions on (shift+tab to cycle)\n"
	idleHint       = "                         new task? /clear to save 308.6k tokens\n"
	wrappedPrompt  = "❯ From the coordinator: the PR is merged. Quick and careful, thank you, and\n" +
		"  the release workflows were a good catch. Nothing else is open, so you are\n" +
		"  free.\n\n"
)

func composer(draft string) string {
	return paneRule + "❯ " + draft + "\n" + paneRule + paneStatusline
}

// The panes follow captures from Claude Code 2.1.358 on Linux, which draws the
// reply marker as ● (U+25CF) in column 0 where macOS draws ⏺ (U+23FA). Every
// case runs with both markers.
func TestQuestionAuthor(t *testing.T) {
	tests := []struct {
		name         string
		pane         string
		wantQuestion bool
		wantModal    bool
	}{
		{
			name: "idle chat under Claude's new task hint",
			pane: wrappedPrompt + "  Ran 1 shell command\n\n" +
				"● The PR is merged, and I've removed its worktree.\n\n" +
				"✻ Cooked for 5s · done 1:48 AM\n" + idleHint + composer(""),
		},
		{
			name: "earlier reply quotes a question mark",
			pane: "● Their screens show only an empty prompt and the hint \"new task?\n" +
				"  /clear to save … tokens\".\n\n✻ Crunched for 57s · done 9:05 AM\n\n" +
				wrappedPrompt + "● I'm waiting for the reviewer, then I'll merge.\n\n" +
				"✻ Cooked for 1s · done 9:05 AM\n\n" + composer("try messaging them again"),
		},
		{
			name: "operator's draft asks a question in a later paragraph",
			pane: "● The PR is merged.\n\n" +
				composer("yes make this fix, and then look at the other thing I\n  mentioned.\n\n  can we tell who the author was?"),
		},
		{
			name: "operator's sent message asks a question in a later paragraph",
			pane: "● The PR is merged.\n\n" +
				"❯ yes make this fix, and then look at the other thing I\n  mentioned.\n\n  can we tell who the author was?\n\n" +
				"✽ Pondering… (3s)\n\n" + composer(""),
		},
		{
			name: "operator's message asks and no reply marker is on screen",
			pane: "❯ yes make this fix.\n\n  can we tell who the author was?\n\n" +
				"✽ Pondering… (3s)\n\n" + composer(""),
		},
		{
			name: "two-line draft that asks nothing, under a reply that quotes a question",
			pane: "● You asked \"which site?\" earlier. It is the public one.\n\n✻ Cooked for 5s · done 9:40 AM\n\n" +
				composer("> it has no users yet\n  NONE of these sites have real users yet. it is only me"),
		},
		{
			name: "operator's draft asks and no reply marker is on screen",
			pane: "  …and that is the last of the notes.\n\n" +
				composer("yes make this fix.\n\n  can we tell who the author was?"),
		},
		{
			name: "half-drawn screen with a reply but no input box",
			pane: wrappedPrompt + "● Waiting for the reviewer. The hint said \"new task?\" again.\n",
		},
		{
			name:         "scrolled reply under the operator's pinned message",
			pane:         "❯ summarise the notes\n  …and that is the last of them.\n\n  Do you want me to open a PR?\n\n✻ Cooked for 5s · done 1:48 AM\n\n" + composer(""),
			wantQuestion: true,
		},
		{
			name: "menu under an earlier frame's input box",
			pane: "● Bash(make test)\n\n" + composer("") + paneRule +
				"  Do you want to proceed?\n  ❯ 1. Yes\n    2. No, and tell Claude what to do differently (esc)\n",
			wantQuestion: true,
			wantModal:    true,
		},
		{
			name:         "menu whose cursor row opens under a rule with no closing rule",
			pane:         "● Pick one?\n\n" + paneRule + "❯ Yes\n  No\n",
			wantQuestion: true,
			wantModal:    true,
		},
		{
			name:         "sent message between two rules is not an input box",
			pane:         paneRule + "❯ fix the build\n\n● It is fixed. Do you want me to open a PR?\n\n" + paneRule,
			wantQuestion: true,
		},
		{
			name: "Claude asks at the end of its reply",
			pane: wrappedPrompt + "● The fix is ready.\n\n  Do you want me to open a PR?\n\n" +
				"✻ Cooked for 5s · done 1:48 AM\n" + idleHint + composer(""),
			wantQuestion: true,
		},
		{
			name:         "Claude's question survives the subagent status row",
			pane:         "● Do you want me to open a PR?\n\n" + composer("") + "  ● main\n  ◯ reviewer  Reading files\n",
			wantQuestion: true,
		},
		{
			name:         "Claude's question survives a quoted prompt in the same reply",
			pane:         "● The pane shows this:\n\n  ❯ ok\n\n  Do you want me to fix it?\n\n" + composer(""),
			wantQuestion: true,
		},
		{
			name:         "question whose reply marker scrolled off the screen",
			pane:         "  …and that is the last of the notes.\n\n  Do you want me to open a PR?\n\n" + composer(""),
			wantQuestion: true,
		},
		{
			name: "permission menu under the operator's message",
			pane: wrappedPrompt + "● Bash(make test)\n\n" + paneRule +
				"  Do you want to proceed?\n  ❯ 1. Yes\n    2. No, and tell Claude what to do differently (esc)\n",
			wantQuestion: true,
			wantModal:    true,
		},
		{
			name: "Ask menu drawn straight under the operator's message",
			pane: "● Done.\n\n" + wrappedPrompt + paneRule +
				"  Ask · Fruit\n\n  Which fruits do you like?\n    1. [✔] Apple\n    2. [ ] Banana\n  ❯    Submit\n\n" +
				"  ↑/↓ to navigate · enter to confirm · esc to cancel\n",
			wantQuestion: true,
			wantModal:    true,
		},
		{
			name:         "menu drawn between rules is not a composer",
			pane:         "● Pick one?\n\n" + paneRule + "❯ 1. Yes\n  2. No\n" + paneRule + "  Chat about this\n",
			wantQuestion: true,
			wantModal:    true,
		},
	}
	for _, tt := range tests {
		for platform, marker := range map[string]string{"linux": "●", "macos": "⏺"} {
			t.Run(tt.name+"/"+platform, func(t *testing.T) {
				pane := []byte(strings.ReplaceAll(tt.pane, "●", marker))
				if got := HasQuestionPrompt(pane); got != tt.wantQuestion {
					t.Errorf("HasQuestionPrompt() = %v, want %v", got, tt.wantQuestion)
				}
				if got := HasModalPrompt(pane); got != tt.wantModal {
					t.Errorf("HasModalPrompt() = %v, want %v", got, tt.wantModal)
				}
			})
		}
	}
}

func TestLinuxReplyMarkerReachesEveryDetector(t *testing.T) {
	if !IsTransientAPIError([]byte("● API Error: 529 Overloaded\n\n" + composer(""))) {
		t.Error("IsTransientAPIError() = false for a banner behind ●, want true")
	}

	prose := []byte("❯ /status\n\n● You've hit your session limit, the docs say.\n\n" + composer(""))
	if got := LastTurnAbovePrompt(prose); got != nil {
		t.Errorf("LastTurnAbovePrompt() = %q for Claude's reply, want nil", got)
	}

	footer := "✻ Baked for 9s · 1 shell still running\n\n"
	if HasWorkingIndicator([]byte(footer + "● Background command \"build\" completed (exit code 0)\n\n" + composer(""))) {
		t.Error("HasWorkingIndicator() = true after ● retired the shell footer, want false")
	}

	if !HasWorkingIndicator([]byte(footer + "  ● main\n  ◯ reviewer  Reading files\n")) {
		t.Error("HasWorkingIndicator() = false when only the agent list follows the footer, want true")
	}

	before, _ := NormalizeSpinner([]byte("● Counting files · 7s\n"))
	blanked, _ := NormalizeSpinner([]byte("  Counting files · 8s\n"))
	if string(before) != string(blanked) {
		t.Errorf("a blinking ● tool timer reads as new output: %q != %q", before, blanked)
	}
}
