package sessionreason

import (
	"fmt"
	"strings"
	"time"
)

// FinalizeFailure formats the persisted blocked reason for a finalize
// pipeline failure. outcome is the models.CronJobOutcome string.
func FinalizeFailure(outcome string, err error) string {
	if err == nil {
		return fmt.Sprintf("finalize failed (%s)", outcome)
	}
	return fmt.Sprintf("finalize failed (%s): %s", outcome, err.Error())
}

const finalizePRFailedPrefix = "finalize failed (pr_failed)"

// FinalizeFailedSentence says in one plain sentence what changes left uncommitted
// or a failed push at the end of a run mean for a person, instead of git's own
// output. It is false for any other reason.
func FinalizeFailedSentence(reason *string) (string, bool) {
	if reason == nil || !strings.HasPrefix(*reason, finalizePRFailedPrefix) {
		return "", false
	}
	if strings.Contains(*reason, "uncommitted") {
		return "Its agent stopped with changes that it didn't commit.", true
	}
	// Other failures come after the push, or have none, and keep their own words.
	if strings.Contains(*reason, "git push") {
		return "Its agent stopped, and its last commits couldn't be sent to GitHub.", true
	}
	return "", false
}

// FinalizeRecovered is the blocked reason for a session left stuck in
// Finalizing after a daemon restart.
func FinalizeRecovered() string {
	return "interrupted during finalize after daemon restart"
}

// FixLoopExhausted is the blocked reason for a genuine fix-loop exhaustion
// (MaxAttempts reached). This preserves the original wording for the real
// case so the generic Blocked default no longer claims a fix loop ran.
func FixLoopExhausted() string {
	return "fix loop exhausted, needs human intervention"
}

// RunBlocked is the blocked reason finalize gives a session whose unattended
// run reported that it ended BLOCKED on a person with reason.
func RunBlocked(reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "no reason given"
	}
	return "run blocked: " + reason
}

// blockedLabels are the leading labels a sentence that already opens with
// "Run blocked: " would repeat.
var blockedLabels = []string{"run blocked:", "blocked:"}

// WithoutBlockedLabel returns reason trimmed, less every leading "run blocked:"
// or "blocked:" label in any case, so a sentence that prefixes "Run blocked: "
// says it once. A reason that is nothing but labels is returned trimmed.
func WithoutBlockedLabel(reason string) string {
	reason = strings.TrimSpace(reason)
	rest := reason
	for {
		cut := false
		for _, label := range blockedLabels {
			if len(rest) >= len(label) && strings.EqualFold(rest[:len(label)], label) {
				rest, cut = strings.TrimSpace(rest[len(label):]), true
			}
		}
		if !cut {
			break
		}
	}
	if rest == "" {
		return reason
	}
	return rest
}

const finalizeQuotaWaitPrefix = "finalize failed (quota_wait): waiting for quota reset at "

// FinalizeQuotaWait records a quota reset in the persisted blocked reason.
func FinalizeQuotaWait(resetAt time.Time) string {
	return finalizeQuotaWaitPrefix + resetAt.UTC().Format(time.RFC3339)
}

// ParseFinalizeQuotaWait reads only the dedicated quota-wait reason.
func ParseFinalizeQuotaWait(reason string) (time.Time, bool) {
	stamp, ok := strings.CutPrefix(reason, finalizeQuotaWaitPrefix)
	if !ok {
		return time.Time{}, false
	}
	reset, err := time.Parse(time.RFC3339, stamp)
	return reset, err == nil && !reset.IsZero()
}
