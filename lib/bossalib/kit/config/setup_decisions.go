package config

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// SetupDecision records one declined machine-level setup check and why it was declined.
type SetupDecision struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// SetupReview records the last review timestamp and seen check IDs for one scope.
type SetupReview struct {
	ReviewedAt time.Time `json:"reviewed_at"`
	CheckIDs   []string  `json:"check_ids"`
}

// RepoSetupReview records the last review timestamp and seen check IDs for one repository.
type RepoSetupReview struct {
	RepoID     string    `json:"repo_id"`
	ReviewedAt time.Time `json:"reviewed_at"`
	CheckIDs   []string  `json:"check_ids"`
}

// SetupDecisions stores machine-scoped setup-check decisions and review records
// in settings.json.
type SetupDecisions struct {
	DeclinedChecks []SetupDecision   `json:"declined,omitempty"`
	MachineReview  *SetupReview      `json:"machine_review,omitempty"`
	RepoReviews    []RepoSetupReview `json:"repo_reviews,omitempty"`
}

// IsZero reports whether no setup decisions or review records are stored so
// encoding/json omits an empty setup_decisions block under omitzero.
func (d SetupDecisions) IsZero() bool {
	return len(d.DeclinedChecks) == 0 && d.MachineReview == nil && len(d.RepoReviews) == 0
}

// Declined returns the recorded decline reason for id, if present.
func (d SetupDecisions) Declined(id string) (string, bool) {
	for _, entry := range d.DeclinedChecks {
		if entry.ID == id {
			return entry.Reason, true
		}
	}
	return "", false
}

// DeclinedMap returns a fresh map of declined check IDs to reasons, or nil
// when no decisions are recorded.
func (d SetupDecisions) DeclinedMap() map[string]string {
	if len(d.DeclinedChecks) == 0 {
		return nil
	}
	out := make(map[string]string, len(d.DeclinedChecks))
	for _, entry := range d.DeclinedChecks {
		out[entry.ID] = entry.Reason
	}
	return out
}

// Decline records or updates a declined setup check, trimming reason and
// keeping DeclinedChecks sorted by ID. It returns true when the block changed.
func (d *SetupDecisions) Decline(id, reason string) bool {
	if d == nil {
		return false
	}
	reason = strings.TrimSpace(reason)
	if id == "" || reason == "" {
		return false
	}
	for i := range d.DeclinedChecks {
		if d.DeclinedChecks[i].ID == id {
			if d.DeclinedChecks[i].Reason == reason {
				return false
			}
			d.DeclinedChecks[i].Reason = reason
			sortConfigSetupDecisions(d.DeclinedChecks)
			return true
		}
	}
	d.DeclinedChecks = append(d.DeclinedChecks, SetupDecision{ID: id, Reason: reason})
	sortConfigSetupDecisions(d.DeclinedChecks)
	return true
}

// Clear removes a declined setup check by ID. It returns true when a decision
// was removed.
func (d *SetupDecisions) Clear(id string) bool {
	if d == nil || len(d.DeclinedChecks) == 0 {
		return false
	}
	before := len(d.DeclinedChecks)
	d.DeclinedChecks = slices.DeleteFunc(d.DeclinedChecks, func(entry SetupDecision) bool {
		return entry.ID == id
	})
	if len(d.DeclinedChecks) == before {
		return false
	}
	if len(d.DeclinedChecks) == 0 {
		d.DeclinedChecks = nil
	}
	return true
}

func sortConfigSetupDecisions(decisions []SetupDecision) {
	slices.SortStableFunc(decisions, func(a, b SetupDecision) int {
		return cmp.Compare(a.ID, b.ID)
	})
}

// MachineReviewed returns a copy of the recorded machine-scope setup review, if any.
func (d SetupDecisions) MachineReviewed() (SetupReview, bool) {
	if d.MachineReview == nil {
		return SetupReview{}, false
	}
	return SetupReview{
		ReviewedAt: d.MachineReview.ReviewedAt,
		CheckIDs:   cloneReviewCheckIDs(d.MachineReview.CheckIDs),
	}, true
}

// RepoReviewed returns a copy of the recorded setup review for repoID, if any.
func (d SetupDecisions) RepoReviewed(repoID string) (SetupReview, bool) {
	if repoID == "" {
		return SetupReview{}, false
	}
	for _, entry := range d.RepoReviews {
		if entry.RepoID == repoID {
			return SetupReview{
				ReviewedAt: entry.ReviewedAt,
				CheckIDs:   cloneReviewCheckIDs(entry.CheckIDs),
			}, true
		}
	}
	return SetupReview{}, false
}

// MarkMachineReviewed replaces the machine-scope review record with sorted,
// deduplicated check IDs and a UTC timestamp.
func (d *SetupDecisions) MarkMachineReviewed(ids []string, at time.Time) {
	if d == nil {
		return
	}
	d.MachineReview = &SetupReview{
		ReviewedAt: at.UTC().Round(0),
		CheckIDs:   normalizeReviewCheckIDs(ids),
	}
}

// MarkRepoReviewed inserts or replaces the review record for repoID with sorted,
// deduplicated check IDs and a UTC timestamp, keeping RepoReviews sorted by RepoID.
func (d *SetupDecisions) MarkRepoReviewed(repoID string, ids []string, at time.Time) {
	if d == nil {
		return
	}
	repoID = strings.TrimSpace(repoID)
	if repoID == "" {
		return
	}
	entry := RepoSetupReview{
		RepoID:     repoID,
		ReviewedAt: at.UTC().Round(0),
		CheckIDs:   normalizeReviewCheckIDs(ids),
	}
	for i := range d.RepoReviews {
		if d.RepoReviews[i].RepoID == repoID {
			d.RepoReviews[i] = entry
			sortRepoSetupReviews(d.RepoReviews)
			return
		}
	}
	d.RepoReviews = append(d.RepoReviews, entry)
	sortRepoSetupReviews(d.RepoReviews)
}

func normalizeReviewCheckIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		trimmed := strings.TrimSpace(id)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func cloneReviewCheckIDs(ids []string) []string {
	if len(ids) == 0 {
		return []string{}
	}
	return slices.Clone(ids)
}

func sortRepoSetupReviews(reviews []RepoSetupReview) {
	slices.SortStableFunc(reviews, func(a, b RepoSetupReview) int {
		return cmp.Compare(a.RepoID, b.RepoID)
	})
}
