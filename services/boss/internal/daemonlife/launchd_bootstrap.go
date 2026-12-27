//go:build darwin

package daemonlife

import (
	"errors"
	"os/exec"
	"time"
)

// bootstrapLaunchAgent loads a job that the caller has just booted out,
// retrying for a bounded time.
//
// BOS-864: an `exit status 5: Input/output error` immediately after a bootout
// is a launchd transition race that succeeds on a plain retry moments later.
//
// The FIRST failure is the one returned, with the output of that same attempt.
// When attempt 1 loses the transition race but launchd registers the job
// anyway, later attempts fail with "already loaded" noise; reporting the last
// error would hide the real cause behind it.
func bootstrapLaunchAgent(domainTarget, plistPath string) ([]byte, error) {
	delays := launchdBootstrapDelays()
	var (
		firstOut []byte
		firstErr error
	)
	for attempt := 0; attempt <= len(delays); attempt++ {
		out, err := runLaunchctl("bootstrap", domainTarget, plistPath)
		if err == nil {
			return nil, nil
		}
		if firstErr == nil {
			firstErr, firstOut = err, out
		}
		if launchctlAlreadyBootstrapped(err) {
			// The job is already registered in the domain, so no further
			// attempt can change the outcome — stop paying the backoff.
			break
		}
		if attempt < len(delays) {
			launchdSleep(delays[attempt])
		}
	}
	return firstOut, firstErr
}

// launchctlAlreadyBootstrapped reports whether a `launchctl bootstrap` failure
// means the job is already registered in the domain, in which case retrying
// cannot help.
//
// Exit code, not message text, following the BOS-627 precedent above
// (bootoutLaunchdService): launchctl's human-readable strings vary across macOS
// builds, its exit codes are plain errno values. 17 is EEXIST ("File exists" —
// the service is already loaded) and 37 is EALREADY ("Operation already in
// progress" — a load is already under way). Both are definitive in the same
// sense 3 and 113 are definitive for bootout. Deliberately NOT listed is 5, the
// generic EIO the BOS-864 incident produced: it is ambiguous, so it keeps
// retrying and is then verified against actual status by
// verifiedRestartOutcome. Misclassifying here can only end the retry early — it
// never changes the error reported (always the first) nor the verified outcome.
func launchctlAlreadyBootstrapped(err error) bool {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return false
	}
	switch exitErr.ExitCode() {
	case 17, 37:
		return true
	default:
		return false
	}
}

const (
	// launchdBootstrapAttempts caps how many `launchctl bootstrap` attempts one
	// restart makes.
	launchdBootstrapAttempts = 6

	// launchdBootstrapRetryWindow caps the TOTAL time spent waiting between
	// those attempts.
	//
	// Bounding the window and not just the attempt count is the point of
	// BOS-977. The incident's bootout had still not released the job well past
	// the old flat 3 x 250ms budget, so the delays have to grow — but growing
	// them under an attempt cap alone silently trades a fixed upgrade race for
	// a genuinely broken bootstrap that takes far longer to report. Five
	// seconds comfortably covers the observed race while still failing fast.
	launchdBootstrapRetryWindow = 5 * time.Second
)

// launchdBootstrapRetryDelay is the FIRST backoff step; each later step doubles
// it until launchdBootstrapRetryWindow is spent. It is a package var so tests
// exercise the retry without sleeping.
var launchdBootstrapRetryDelay = 250 * time.Millisecond

// launchdSleep is the wait between bootstrap attempts. It is a package var so a
// test can drive the bounded window on a simulated clock rather than real time.
var launchdSleep = time.Sleep

// launchdBootstrapDelays returns the ordered waits between the bounded
// bootstrap attempts: each step doubles the one before it, and the schedule is
// truncated so the waits can never total more than
// launchdBootstrapRetryWindow — including the final step, which is clamped to
// whatever is left of the window rather than dropped.
//
// A zero base delay (what tests set) keeps every attempt and drops only the
// waiting, so the retry's shape stays observable without real time passing.
func launchdBootstrapDelays() []time.Duration {
	delays := make([]time.Duration, 0, launchdBootstrapAttempts-1)
	remaining := launchdBootstrapRetryWindow
	delay := launchdBootstrapRetryDelay
	for len(delays) < launchdBootstrapAttempts-1 {
		if delay <= 0 {
			delays = append(delays, 0)
			continue
		}
		if remaining <= 0 {
			break
		}
		if delay > remaining {
			delay = remaining
		}
		delays = append(delays, delay)
		remaining -= delay
		delay *= 2
	}
	return delays
}
