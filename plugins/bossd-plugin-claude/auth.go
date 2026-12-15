package main

import (
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/contract/plugin/agenterr"
)

// ErrSubscriptionDisabled is the typed sentinel surfaced via Runner.ExitError
// when claude refuses to run because the organization disabled Claude
// subscription access. It clears only when an admin re-enables access, so the
// host treats it as a settled credential failure. The text is DUPLICATED in
// services/bossd/internal/accountwiring/credcheck.go (claudeAuthRequiredMarkers)
// and pinned from both sides by tests.
var ErrSubscriptionDisabled subscriptionDisabledErr = "claude subscription access disabled: ask the organization admin to enable it or use an Anthropic API key"

type subscriptionDisabledErr string

func (e subscriptionDisabledErr) Error() string { return string(e) }

// classifyPostExit is the PostExit hook: a suspension signature in the tail
// becomes ErrSubscriptionDisabled, otherwise a usage cap or rate limit is
// upgraded as before.
func classifyPostExit(logger zerolog.Logger, orig error, tail []byte, now time.Time) error {
	if orig == nil {
		return nil
	}
	if _, ok := agenterr.SuspensionReason(string(tail)); ok {
		return ErrSubscriptionDisabled
	}
	return classifyUsageCap(logger, tail, now)
}
