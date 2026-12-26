package config

import (
	"cmp"
	"slices"
)

// How the TUI home draws sub-sessions.
const (
	SubSessionsNested = "nested"
	SubSessionsFlat   = "flat"
	SubSessionsHidden = "hidden"
)

// What the TUI home groups sessions by.
const (
	GroupByStatus     = "status"
	GroupByMachine    = "machine"
	GroupByNone       = "none"
	GroupByParent     = "parent"
	GroupByRepository = "repository"
)

// SubSessionsModes lists the sub-session modes in the order they are offered,
// the default first.
func SubSessionsModes() []string {
	return []string{SubSessionsNested, SubSessionsFlat, SubSessionsHidden}
}

// HomeGroupings lists the groupings in the order they are offered, the default
// first.
func HomeGroupings() []string {
	return []string{GroupByStatus, GroupByMachine, GroupByNone, GroupByParent, GroupByRepository}
}

// oneOf is value when it is offered, else the first of offered.
func oneOf(value string, offered []string) string {
	if slices.Contains(offered, value) {
		return value
	}
	return cmp.Or(offered...)
}

// SubSessionsMode is the chosen sub-session mode.
func (s Settings) SubSessionsMode() string { return oneOf(s.HomeSubSessions, SubSessionsModes()) }

// HomeGrouping is the chosen grouping.
func (s Settings) HomeGrouping() string { return oneOf(s.HomeGroupBy, HomeGroupings()) }
