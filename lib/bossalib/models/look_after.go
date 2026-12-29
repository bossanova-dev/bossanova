package models

import "encoding/json"

// LookAfterChoice is the person's answer to the offer to look after the pull
// requests they opened without a session. Empty means they have not answered.
type LookAfterChoice string

const (
	LookAfterUnasked LookAfterChoice = ""
	LookAfterNone    LookAfterChoice = "none"
	LookAfterAll     LookAfterChoice = "all"
	LookAfterChosen  LookAfterChoice = "chosen"
)

// LookAfterPRs is how the daemon looks after a repository's open pull requests
// that no session made.
type LookAfterPRs struct {
	Choice LookAfterChoice `json:"choice"`
	// Chosen are the only ones looked after with LookAfterChosen.
	Chosen []int `json:"chosen,omitempty"`
	// ShouldFix pushes fixes for failing checks and conflicts to their branches.
	ShouldFix     bool `json:"fix"`
	ShouldReview  bool `json:"review"`
	IncludeDrafts bool `json:"drafts"`
	// ReviewTeammates reviews other people's too, and never pushes to them.
	ReviewTeammates bool `json:"teammates"`
}

// ParseLookAfterPRs reads the stored settings. Unreadable ones look after
// nothing, because what they allow is pushing to a person's branches.
func ParseLookAfterPRs(stored string) LookAfterPRs {
	if stored == "" {
		return LookAfterPRs{ShouldFix: true, ShouldReview: true}
	}
	var settings LookAfterPRs
	if err := json.Unmarshal([]byte(stored), &settings); err != nil {
		return LookAfterPRs{Choice: LookAfterNone}
	}
	return settings
}

// CanRepair reports whether failing checks and conflicts on the session's pull
// request may be fixed without asking. One that was opened outside Bossanova
// follows the answer to the offer, not the repository's own setting.
func (r *Repo) CanRepair(sess *Session) bool {
	if sess.IsOpenedOutside {
		return r.LookAfterPRs.ShouldFix && r.LookAfterPRs.Choice != LookAfterNone && !sess.IsVerifyOnly
	}
	return r.CanAutoRepair
}
