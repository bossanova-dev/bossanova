package main

import (
	"errors"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// disabledSubscriptionTail is the provider text claude prints, inside a
// stream-json result line, when the organization has switched off Claude
// subscription access (2026-12-15 incident).
const disabledSubscriptionTail = `{"type":"result","is_error":true,"result":"Your organization has disabled Claude subscription access for Claude Code · Use an Anthropic API key instead, or ask your admin to enable access"}` + "\n"

// TestClassifyPostExitSubscriptionDisabled pins the sentinel the host copies
// into credcheck.go's claudeAuthRequiredMarkers.
func TestClassifyPostExitSubscriptionDisabled(t *testing.T) {
	isolateCaptureDir(t)
	orig := errors.New("exit status 1")
	got := classifyPostExit(zerolog.Nop(), orig, padTail(disabledSubscriptionTail), time.Now())
	if !errors.Is(got, ErrSubscriptionDisabled) {
		t.Fatalf("got %v want ErrSubscriptionDisabled", got)
	}
	if want := "claude subscription access disabled: ask the organization admin to enable it or use an Anthropic API key"; got.Error() != want {
		t.Fatalf("sentinel text drifted: got %q want %q", got.Error(), want)
	}
	if err := classifyPostExit(zerolog.Nop(), nil, padTail(disabledSubscriptionTail), time.Now()); err != nil {
		t.Fatalf("clean exit must stay nil, got %v", err)
	}
	if err := classifyPostExit(zerolog.Nop(), orig, padTail("boom"), time.Now()); err != nil {
		t.Fatalf("unrelated tail must leave exit unchanged, got %v", err)
	}
}
