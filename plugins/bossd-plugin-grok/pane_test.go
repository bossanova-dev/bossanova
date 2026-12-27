package main

import (
	"testing"
	"time"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// Every capture under testdata/panes is a real `tmux capture-pane -p` of grok
// 1.0.116 in minimal mode.
func TestPaneStates(t *testing.T) {
	type state struct{ hasPrompt, blocks, isWorking, isLimited bool }
	idle, asking := state{}, state{hasPrompt: true, blocks: true}
	tests := map[string]state{
		"idle":                   idle,
		"resumed":                idle,
		"pasted":                 idle,
		"after-reject":           idle,
		"after-plan":             idle,
		"working":                {isWorking: true},
		"background-job":         {isWorking: true},
		"usage-limit":            {isLimited: true},
		"trust":                  {blocks: true},
		"signed-out":             asking,
		"question":               asking,
		"choices-text-open":      asking,
		"question-typed-wrapped": asking,
		"permission-command":     asking,
		"permission-write":       asking,
		// The spinner still turns above a plan waiting for approval.
		"plan": asking,
	}
	s, _ := newTestServer(t)
	for name, want := range tests {
		t.Run(name, func(t *testing.T) {
			content := paneCapture(t, name)
			prompt, _ := s.HasQuestionPrompt(t.Context(), &bossanovav1.HasQuestionPromptRequest{PaneContent: content})
			working, _ := s.HasWorkingIndicator(t.Context(), &bossanovav1.HasWorkingIndicatorRequest{PaneContent: content})
			limit, _ := s.DetectUsageLimit(t.Context(), &bossanovav1.DetectUsageLimitRequest{PaneContent: content})
			got := state{prompt.GetHasPrompt(), prompt.GetBlocksInput(), working.GetIsWorking(), limit.GetLimited()}
			if got != want {
				t.Errorf("state = %+v; want %+v", got, want)
			}
		})
	}
}

func TestUsageLimitResetTime(t *testing.T) {
	now := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	isLimited, resetAt := readPane(paneCapture(t, "usage-limit")).usageLimit(now)
	if !isLimited || resetAt == nil || !resetAt.Equal(now.Add(2*time.Hour)) {
		t.Fatalf("limited=%v reset=%v; want the two hours the message names", isLimited, resetAt)
	}
}

// A limit that ended an earlier turn stays in the scrollback; the newest turn
// decides.
func TestUsageLimitIgnoresEarlierTurns(t *testing.T) {
	content := "❯ first\nRetry failed: usage_limit: You have reached your usage limit. Resets in 2 hours.\n" +
		"❯ again\nDone.\nWorked for 2s\nminimal · /help\n❯\nGrok 4.6 · 1k / 500k (1%) · ctrl+o transcript\n"
	if isLimited, _ := readPane([]byte(content)).usageLimit(time.Now()); isLimited {
		t.Fatal("a limit from an earlier turn still counts")
	}
}
