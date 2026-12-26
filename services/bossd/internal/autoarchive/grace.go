package autoarchive

import "time"

const (
	// startGrace is how long after the daemon starts, or wakes from sleep,
	// nothing is archived, so it can look at its panes and PRs first.
	startGrace = time.Hour
	// sleepGap is the pause between two ticks that means the machine slept or
	// the daemon was down.
	sleepGap = 10 * time.Minute
	// longAbsence and absenceGrace: after more than a day away nothing is
	// archived for a day, so a person can come back to their sessions before
	// any of them goes.
	longAbsence  = 24 * time.Hour
	absenceGrace = 24 * time.Hour
)

// quietUntil is the earliest time anything may be archived after a tick at now,
// given the previous tick (zero when there was none) and whether this is the
// first tick since the daemon started. current is the standing deadline.
func quietUntil(current, previous, now time.Time, isStart bool) time.Time {
	gap := now.Sub(previous)
	var until time.Time
	switch {
	case !previous.IsZero() && gap > longAbsence:
		until = now.Add(absenceGrace)
	case isStart || previous.IsZero() || gap > sleepGap:
		until = now.Add(startGrace)
	}
	if until.After(current) {
		return until
	}
	return current
}
