package domain

import "time"

// SameCodeState is what was decided about two sessions that change the same
// function.
type SameCodeState string

const (
	// SameCodeIgnored means a person said the two are fine side by side.
	SameCodeIgnored SameCodeState = "ignored"
	// SameCodeStacking means the newer session moves onto the older one as soon
	// as its agent lets it.
	SameCodeStacking SameCodeState = "stacking"
	// SameCodeConflicting is SameCodeStacking once the newer session's agent was
	// asked to resolve a conflict the move ran into. It is asked only once.
	SameCodeConflicting SameCodeState = "conflicting"
	// SameCodeStacked means the newer session was put on the older one. It is
	// not done again if somebody takes it off.
	SameCodeStacked SameCodeState = "stacked"
)

// SameCodePair is two sessions that change the same function, and what was
// decided about them.
type SameCodePair struct {
	// SessionID is the newer session, and OtherSessionID the older one, on
	// OtherBranch.
	SessionID, OtherSessionID, OtherBranch string
	State                                  SameCodeState
	FunctionName, File                     string
	// IsTold and IsOtherTold say whether the newer and the older session's
	// agents were told. An agent that is not at work is not.
	IsTold, IsOtherTold bool
	// IsAsked says that a person asked for the move. Bossanova itself does not
	// move a pull request that was reviewed.
	IsAsked bool
	// IsReviewed says that only a review kept the newer session from being
	// stacked. It is known of a pair nobody decided about, and not stored.
	IsReviewed bool
	CreatedAt  time.Time
}
