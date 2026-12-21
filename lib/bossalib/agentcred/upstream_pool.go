package agentcred

import (
	"sort"
	"time"
)

// Pool health values, from best to worst.
const (
	// PoolHealthOK means every key in the pool can take a request now.
	PoolHealthOK = "ok"
	// PoolHealthDegraded means some keys can and some cannot.
	PoolHealthDegraded = "degraded"
	// PoolHealthDown means no key can take a request now.
	PoolHealthDown = "down"
)

// PoolMember is the listing state of one key in a third-party pool. It holds
// no credential; callers fill it from an account row.
type PoolMember struct {
	// Name is the pool the key belongs to.
	Name    string
	BaseURL string
	// Active is false for a disabled account.
	Active bool
	// HealthOK is false for an account the daemon marked failed.
	HealthOK bool
	// AuthInvalid is true when the last credential check found the key rejected.
	AuthInvalid bool
	// CooldownUntil is the zero time when the key is not cooling.
	CooldownUntil time.Time
}

// PoolSummary counts a pool's keys and rolls their state into one health value.
type PoolSummary struct {
	Name    string `json:"name"`
	BaseURL string `json:"base_url"`
	// Keys is every key in the pool; the rest split it.
	Keys     int `json:"keys"`
	Ready    int `json:"ready"`
	Cooling  int `json:"cooling"`
	Failed   int `json:"failed"`
	Disabled int `json:"disabled"`
	// Health is ok, degraded or down.
	Health string `json:"health"`
}

// SummarizePools groups members by pool name and counts them, sorted by name.
// A disabled key counts as disabled whatever else is true of it; a rejected or
// failed key counts as failed; a cooling key counts as cooling; the rest are
// ready.
func SummarizePools(members []PoolMember, now time.Time) []PoolSummary {
	byName := map[string]*PoolSummary{}
	for _, m := range members {
		if m.Name == "" {
			continue
		}
		s := byName[m.Name]
		if s == nil {
			s = &PoolSummary{Name: m.Name, BaseURL: m.BaseURL}
			byName[m.Name] = s
		}
		s.Keys++
		switch {
		case !m.Active:
			s.Disabled++
		case !m.HealthOK || m.AuthInvalid:
			s.Failed++
		case m.CooldownUntil.After(now):
			s.Cooling++
		default:
			s.Ready++
		}
	}
	out := make([]PoolSummary, 0, len(byName))
	for _, s := range byName {
		switch {
		case s.Ready == s.Keys:
			s.Health = PoolHealthOK
		case s.Ready > 0:
			s.Health = PoolHealthDegraded
		default:
			s.Health = PoolHealthDown
		}
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
