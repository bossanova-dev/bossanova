package ui

import "time"

const (
	// liveReadGap is the least time between two reads for changes while the
	// terminal has the focus, and blurredLiveReadGap while it does not. A busy
	// computer changes something nearly all the time.
	liveReadGap        = time.Second
	blurredLiveReadGap = 3 * time.Second
	// liveSafetyInterval bounds what a missed change, or a value that changes
	// without one, such as an open port, can cost.
	liveSafetyInterval = 15 * time.Second
)

// SessionsChangedMsg says that sessions changed on the daemon. No IDs means that
// any of them may have.
type SessionsChangedMsg struct{ IDs []string }

// LiveReads decides when a view reads again: on a timer while nothing reports
// changes to it, and otherwise when something changed.
type LiveReads struct {
	On    bool
	dueAt time.Time
}

// PollDue reports whether the timer should read, last being the latest read.
func (l LiveReads) PollDue(focused bool, last, now time.Time) bool {
	if l.On {
		return now.Sub(last) >= liveSafetyInterval
	}
	return PollDue(focused, last, now)
}

// Changed reports whether a change is read now. Otherwise it is due again after
// wait, or, when wait is zero, a read that is already due covers it.
func (l *LiveReads) Changed(focused bool, last, now time.Time) (due bool, wait time.Duration) {
	if now.Before(l.dueAt) {
		return false, 0
	}
	gap := liveReadGap
	if !focused {
		gap = blurredLiveReadGap
	}
	wait = gap - now.Sub(last)
	if wait <= 0 {
		return true, 0
	}
	l.dueAt = now.Add(wait)
	return false, wait
}
