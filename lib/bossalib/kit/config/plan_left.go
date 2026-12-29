package config

const (
	defaultPlanLeftKeepPercent   = 15
	defaultPlanLeftStartHours    = 12
	defaultPlanLeftMaxWaitingPRs = 10
)

// PlanLeft says when planned tickets are offered for the part of a weekly
// limit that would otherwise expire. Nil fields mean the default.
type PlanLeft struct {
	Offer *bool `json:"offer,omitempty"`
	// KeepPercent of the weekly limit stays for the person.
	KeepPercent *int `json:"keep_percent,omitempty"`
	// StartHours before the reset the offer comes.
	StartHours *int `json:"start_hours,omitempty"`
	// MaxWaitingPRs is with how many pull requests waiting for the person
	// tickets still start.
	MaxWaitingPRs *int `json:"max_waiting_prs,omitempty"`
}

// ShouldOffer resolves Offer.
func (p PlanLeft) ShouldOffer() bool { return p.Offer == nil || *p.Offer }

// Keep resolves KeepPercent.
func (p PlanLeft) Keep() int { return valueOr(p.KeepPercent, defaultPlanLeftKeepPercent) }

// Hours resolves StartHours.
func (p PlanLeft) Hours() int { return valueOr(p.StartHours, defaultPlanLeftStartHours) }

// WaitingPRs resolves MaxWaitingPRs.
func (p PlanLeft) WaitingPRs() int { return valueOr(p.MaxWaitingPRs, defaultPlanLeftMaxWaitingPRs) }

func valueOr(value *int, fallback int) int {
	if value == nil {
		return fallback
	}
	return *value
}
