package domain

import "time"

// PlanLeft is what is known about the end of one account's weekly limit.
type PlanLeft struct {
	AccountID string
	// WeeklyWork makes up a whole weekly limit, from when it was last known.
	WeeklyWork float64
	// AnsweredResetAt is the reset the person last answered for.
	AnsweredResetAt time.Time
	// Tickets are the ones they chose. None means not this week.
	Tickets []PlanLeftTicket
}

// PlanLeftTicket is one planned ticket that could use what is left.
type PlanLeftTicket struct {
	ID       string `json:"id"`
	RepoID   string `json:"repo_id"`
	RepoName string `json:"repo_name"`
	Title    string `json:"title"`
	URL      string `json:"url,omitempty"`
	// Share of a weekly limit it should use, a guess.
	Share     float64             `json:"share"`
	State     PlanLeftTicketState `json:"state"`
	SessionID string              `json:"session_id,omitempty"`
}

type PlanLeftTicketState string

const (
	PlanLeftFits     PlanLeftTicketState = "fits"
	PlanLeftTooBig   PlanLeftTicketState = "too_big"
	PlanLeftWaiting  PlanLeftTicketState = "waiting"
	PlanLeftBuilding PlanLeftTicketState = "building"
	PlanLeftPaused   PlanLeftTicketState = "paused"
	PlanLeftBuilt    PlanLeftTicketState = "built"
	PlanLeftFailed   PlanLeftTicketState = "failed"
)

// TicketBuild is what one finished build used, as work: tokens weighed by
// their price.
type TicketBuild struct {
	RepoID   string
	TicketID string
	Work     float64
}

// PlannedTicket is one ticket ready to build, as the tracker lists it.
type PlannedTicket struct {
	ID    string
	Title string
	URL   string
	// Priority is 1 for urgent to 4 for low, and 0 for none.
	Priority int
	// Estimate is nil when nobody estimated it.
	Estimate *int
}
