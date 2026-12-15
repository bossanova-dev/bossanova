package account

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"
)

// stubRegistry is a spy implementation of Registry for tests.
type stubRegistry struct {
	accounts   []Meta
	getErr     error
	touchErr   error
	listErr    error
	listCalls  int
	getCalls   int
	touchCalls int
	touchedID  string
	touchedAt  time.Time
}

func (s *stubRegistry) List(_ context.Context) ([]Meta, error) {
	s.listCalls++
	if s.listErr != nil {
		return nil, s.listErr
	}
	return s.accounts, nil
}

func (s *stubRegistry) Get(_ context.Context, id string) (Meta, bool, error) {
	s.getCalls++
	if s.getErr != nil {
		return Meta{}, false, s.getErr
	}
	for _, a := range s.accounts {
		if a.ID == id {
			return a, true, nil
		}
	}
	return Meta{}, false, nil
}

func (s *stubRegistry) TouchLastUsed(_ context.Context, id string, at time.Time) error {
	s.touchCalls++
	s.touchedID = id
	s.touchedAt = at
	return s.touchErr
}

// stubMaterializer is a spy implementation of Materializer for tests.
type stubMaterializer struct {
	supports        bool
	supportsErr     error
	env             map[string]string
	materializeErr  error
	supportsCalls   int
	materializeCall int
	materializedID  string
}

func (m *stubMaterializer) SupportsRotation(_ context.Context, _ string) (bool, error) {
	m.supportsCalls++
	if m.supportsErr != nil {
		return false, m.supportsErr
	}
	return m.supports, nil
}

func (m *stubMaterializer) MaterializeAgentAccount(_ context.Context, accountID string) (map[string]string, error) {
	m.materializeCall++
	m.materializedID = accountID
	if m.materializeErr != nil {
		return nil, m.materializeErr
	}
	return m.env, nil
}

func ptrTime(t time.Time) *time.Time { return &t }

func TestDefaultAccountID(t *testing.T) {
	now := time.Date(2026, 7, 5, 12, 0, 0, 0, time.UTC)
	past := now.Add(-time.Hour) // 1h old ⇒ stale (default window is 30m)
	future := now.Add(time.Hour)
	recent := now.Add(-5 * time.Minute) // within the 30m window ⇒ fresh
	edgeFresh := now.Add(-30 * time.Minute)
	edgeStale := now.Add(-30*time.Minute - time.Second)
	soon := now.Add(2 * time.Hour)
	mid := now.Add(3 * time.Hour)
	later := now.Add(5 * time.Hour)

	tests := []struct {
		name     string
		accounts []Meta
		provider string
		want     string
	}{
		{
			name:     "no accounts yields empty",
			accounts: nil,
			provider: "claude",
			want:     "",
		},
		{
			name: "lowest priority active healthy non-cooling wins",
			accounts: []Meta{
				{ID: "a", Provider: "claude", Status: "active", Health: "ok", Priority: 1},
				{ID: "b", Provider: "claude", Status: "active", Health: "ok", Priority: 5},
				{ID: "c", Provider: "claude", Status: "active", Health: "ok", Priority: 3},
			},
			provider: "claude",
			want:     "a",
		},
		{
			name: "tier-1 healthy non-cooling beats a lower-priority cooling account",
			accounts: []Meta{
				{ID: "cool", Provider: "claude", Status: "active", Health: "ok", Priority: 1, CoolingUntil: ptrTime(future)},
				{ID: "hot", Provider: "claude", Status: "active", Health: "ok", Priority: 9},
			},
			provider: "claude",
			want:     "hot",
		},
		{
			name: "cooling active binds via tier-2 fallback (disabled ignored)",
			accounts: []Meta{
				{ID: "a", Provider: "claude", Status: "active", Health: "ok", Priority: 5, CoolingUntil: ptrTime(future)},
				{ID: "b", Provider: "claude", Status: "disabled", Health: "ok", Priority: 9},
			},
			provider: "claude",
			want:     "a",
		},
		{
			name: "past cooling is eligible again",
			accounts: []Meta{
				{ID: "a", Provider: "claude", Status: "active", Health: "ok", Priority: 5, CoolingUntil: ptrTime(past)},
			},
			provider: "claude",
			want:     "a",
		},
		{
			name: "wrong provider ignored",
			accounts: []Meta{
				{ID: "a", Provider: "codex", Status: "active", Health: "ok", Priority: 9},
			},
			provider: "claude",
			want:     "",
		},
		{
			name: "failed-health account is skipped even at lower priority",
			accounts: []Meta{
				{ID: "a", Provider: "claude", Status: "active", Health: "failed", Priority: 1},
				{ID: "b", Provider: "claude", Status: "active", Health: "ok", Priority: 5},
			},
			provider: "claude",
			want:     "b",
		},
		{
			name: "only failed-health active account binds via tier-2 fallback",
			accounts: []Meta{
				{ID: "a", Provider: "claude", Status: "active", Health: "failed", Priority: 1},
			},
			provider: "claude",
			want:     "a",
		},
		{
			name: "tie-break prefers least-recently used (LRU)",
			accounts: []Meta{
				{ID: "a", Provider: "claude", Status: "active", Health: "ok", Priority: 5, LastUsedAt: ptrTime(past)},
				{ID: "b", Provider: "claude", Status: "active", Health: "ok", Priority: 5, LastUsedAt: ptrTime(now)},
			},
			provider: "claude",
			want:     "a",
		},
		{
			name: "tie-break prefers never-used over used",
			accounts: []Meta{
				{ID: "a", Provider: "claude", Status: "active", Health: "ok", Priority: 5, LastUsedAt: ptrTime(past)},
				{ID: "b", Provider: "claude", Status: "active", Health: "ok", Priority: 5},
			},
			provider: "claude",
			want:     "b",
		},
		{
			name: "tie-break falls back to lexical id when last-used equal",
			accounts: []Meta{
				{ID: "z", Provider: "claude", Status: "active", Health: "ok", Priority: 5},
				{ID: "a", Provider: "claude", Status: "active", Health: "ok", Priority: 5},
			},
			provider: "claude",
			want:     "a",
		},
		{
			// yuki is priority-preferred (lower Priority) but fresh-capped at 100%
			// of its 7d window; dave is fresh at 5%. Util must override priority.
			name: "fresh-capped-vs-fresh-idle→picks-idle",
			accounts: []Meta{
				{ID: "yuki", Provider: "claude", Status: "active", Health: "ok", Priority: 1, UsageFetchedAt: ptrTime(recent), Util7d: 1.0},
				{ID: "dave", Provider: "claude", Status: "active", Health: "ok", Priority: 5, UsageFetchedAt: ptrTime(recent), Util5h: 0.05},
			},
			provider: "claude",
			want:     "dave",
		},
		{
			// Both snapshots are older than the 30m window: capped readings are
			// ignored and selection is byte-identical to today's moreEligible
			// (priority 1 wins over priority 5).
			name: "both-stale→identical",
			accounts: []Meta{
				{ID: "a", Provider: "claude", Status: "active", Health: "ok", Priority: 1, UsageFetchedAt: ptrTime(past), Util5h: 1.0},
				{ID: "b", Provider: "claude", Status: "active", Health: "ok", Priority: 5, UsageFetchedAt: ptrTime(past), Util5h: 0.05},
			},
			provider: "claude",
			want:     "a",
		},
		{
			// Explicit priority outranks freshness.
			name: "priority-beats-freshness",
			accounts: []Meta{
				{ID: "stale", Provider: "claude", Status: "active", Health: "ok", Priority: 1, UsageFetchedAt: ptrTime(past)},
				{ID: "fresh", Provider: "claude", Status: "active", Health: "ok", Priority: 5, UsageFetchedAt: ptrTime(recent), Util5h: 0.1},
			},
			provider: "claude",
			want:     "stale",
		},
		{
			// UsageFetchedAt nil on all ⇒ unknown ⇒ today's priority/LRU ordering.
			name: "unknown-usage→priority-LRU",
			accounts: []Meta{
				{ID: "a", Provider: "claude", Status: "active", Health: "ok", Priority: 5},
				{ID: "b", Provider: "claude", Status: "active", Health: "ok", Priority: 1},
			},
			provider: "claude",
			want:     "b",
		},
		{
			// Every fresh candidate is capped ⇒ tier-1 empty ⇒ tier-2 returns the
			// soonest reset. capB (Reset7d=soon) beats capA (Reset5h=later) even
			// though capA has the lower priority.
			name: "all-capped→soonest-reset",
			accounts: []Meta{
				{ID: "capA", Provider: "claude", Status: "active", Health: "ok", Priority: 1, UsageFetchedAt: ptrTime(recent), Util5h: 1.0, Reset5h: ptrTime(later)},
				{ID: "capB", Provider: "claude", Status: "active", Health: "ok", Priority: 5, UsageFetchedAt: ptrTime(recent), Util7d: 1.0, Reset7d: ptrTime(soon)},
			},
			provider: "claude",
			want:     "capB",
		},
		{
			// "both" is capped on BOTH windows (Util5h>=1 AND Util7d>=1) with both
			// resets set: earliestReset must pick the earlier of the two
			// (Reset7d=soon < Reset5h=later), so "both" recovers at soon and beats
			// "other2" (recovers at mid) in tier-2 — exercising the dual-capped
			// min-within-account branch even though other2 has the lower priority.
			name: "all-capped: dual-capped account ranked by its earliest reset",
			accounts: []Meta{
				{ID: "both", Provider: "claude", Status: "active", Health: "ok", Priority: 5, UsageFetchedAt: ptrTime(recent), Util5h: 1.0, Util7d: 1.0, Reset5h: ptrTime(later), Reset7d: ptrTime(soon)},
				{ID: "other2", Provider: "claude", Status: "active", Health: "ok", Priority: 1, UsageFetchedAt: ptrTime(recent), Util7d: 1.0, Reset7d: ptrTime(mid)},
			},
			provider: "claude",
			want:     "both",
		},
		{
			// Both fresh candidates are capped ⇒ tier-2. capKnown has a known
			// soonest reset; capUnknown is capped with no reset time at all. A
			// known recovery instant must beat an unknown one, so capKnown wins
			// even though capUnknown has the lower (preferred) priority.
			name: "all-capped: known-reset beats unknown-reset",
			accounts: []Meta{
				{ID: "capUnknown", Provider: "claude", Status: "active", Health: "ok", Priority: 1, UsageFetchedAt: ptrTime(recent), Util5h: 1.0},
				{ID: "capKnown", Provider: "claude", Status: "active", Health: "ok", Priority: 5, UsageFetchedAt: ptrTime(recent), Util7d: 1.0, Reset7d: ptrTime(soon)},
			},
			provider: "claude",
			want:     "capKnown",
		},
		{
			// A snapshot stamped in the future (clock skew / corrupt data) is not
			// trustworthy: its capped reading is ignored, so the future account
			// stays selectable and its priority 1 wins over the unknown account.
			name: "future fetched-at is not fresh (capped reading ignored)",
			accounts: []Meta{
				{ID: "future", Provider: "claude", Status: "active", Health: "ok", Priority: 1, UsageFetchedAt: ptrTime(future), Util5h: 1.0},
				{ID: "other", Provider: "claude", Status: "active", Health: "ok", Priority: 5},
			},
			provider: "claude",
			want:     "future",
		},
		{
			// Snapshot exactly at the window edge counts as fresh, so the capped
			// edge account is excluded from tier-1 and the unknown-usage account
			// wins despite its lower priority. (other has unknown usage so the
			// only differentiator is edge's freshness.)
			name: "staleness boundary: edge is fresh (capped excluded)",
			accounts: []Meta{
				{ID: "edge", Provider: "claude", Status: "active", Health: "ok", Priority: 1, UsageFetchedAt: ptrTime(edgeFresh), Util5h: 1.0},
				{ID: "other", Provider: "claude", Status: "active", Health: "ok", Priority: 5},
			},
			provider: "claude",
			want:     "other",
		},
		{
			// One second past the window ⇒ stale ⇒ capped reading ignored ⇒ edge
			// stays selectable and its priority 1 wins today's ordering over the
			// unknown-usage account.
			name: "staleness boundary: one second past is stale",
			accounts: []Meta{
				{ID: "edge", Provider: "claude", Status: "active", Health: "ok", Priority: 1, UsageFetchedAt: ptrTime(edgeStale), Util5h: 1.0},
				{ID: "other", Provider: "claude", Status: "active", Health: "ok", Priority: 5},
			},
			provider: "claude",
			want:     "edge",
		},
		{
			// BOS-429: within an equal-priority band (usage unknown ⇒ no util
			// signal), the account whose weekly quota resets soonest in the future
			// wins even though the other account is the LRU-idler. Expiry sits above
			// LRU: b (resets in 2h) beats a (resets in 5h) despite a being idler.
			name: "weekly-expiry: soonest future reset beats LRU",
			accounts: []Meta{
				{ID: "a", Provider: "claude", Status: "active", Health: "ok", Priority: 5, LastUsedAt: ptrTime(past), Reset7d: ptrTime(later)},
				{ID: "b", Provider: "claude", Status: "active", Health: "ok", Priority: 5, LastUsedAt: ptrTime(now), Reset7d: ptrTime(soon)},
			},
			provider: "claude",
			want:     "b",
		},
		{
			// A known future reset outranks both a nil (never probed) and a past
			// (already-rolled) reset, which fall together to the LRU tiebreak. "fut"
			// wins over the idler nil/past accounts.
			name: "weekly-expiry: future reset beats nil and past (both fall to LRU)",
			accounts: []Meta{
				{ID: "fut", Provider: "claude", Status: "active", Health: "ok", Priority: 5, LastUsedAt: ptrTime(now), Reset7d: ptrTime(soon)},
				{ID: "pst", Provider: "claude", Status: "active", Health: "ok", Priority: 5, LastUsedAt: ptrTime(past), Reset7d: ptrTime(past)},
				{ID: "nul", Provider: "claude", Status: "active", Health: "ok", Priority: 5, LastUsedAt: ptrTime(past)},
			},
			provider: "claude",
			want:     "fut",
		},
		{
			// Explicit Priority still dominates weekly-expiry: a later-expiring
			// priority-1 account beats a sooner-expiring priority-5 one.
			name: "weekly-expiry: explicit priority dominates",
			accounts: []Meta{
				{ID: "p1later", Provider: "claude", Status: "active", Health: "ok", Priority: 1, Reset7d: ptrTime(later)},
				{ID: "p5soon", Provider: "claude", Status: "active", Health: "ok", Priority: 5, Reset7d: ptrTime(soon)},
			},
			provider: "claude",
			want:     "p1later",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reg := &stubRegistry{accounts: tc.accounts}
			r := NewResolver(reg, &stubMaterializer{}, zerolog.Nop())
			got, err := r.DefaultAgentAccountID(context.Background(), tc.provider, "", now)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("DefaultAgentAccountID = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestDefaultAccountID_NeverProbes proves the selection path is cache-only: it
// reads the registry once (List) and never touches the materializer (no probe,
// no MaterializeAgentAccount) nor per-account Get.
func TestDefaultAccountID_NeverProbes(t *testing.T) {
	now := time.Date(2026, 7, 5, 12, 0, 0, 0, time.UTC)
	recent := now.Add(-5 * time.Minute)
	reg := &stubRegistry{accounts: []Meta{
		{ID: "a", Provider: "claude", Status: "active", Health: "ok", Priority: 1, UsageFetchedAt: ptrTime(recent), Util7d: 1.0},
		{ID: "b", Provider: "claude", Status: "active", Health: "ok", Priority: 5, UsageFetchedAt: ptrTime(recent), Util5h: 0.05},
	}}
	mat := &panicMaterializer{t: t}
	r := NewResolver(reg, mat, zerolog.Nop())
	got, err := r.DefaultAgentAccountID(context.Background(), "claude", "", now)
	if err != nil {
		t.Fatalf("DefaultAgentAccountID: %v", err)
	}
	if got != "b" {
		t.Fatalf("want b (fresh low-util), got %q", got)
	}
	if reg.listCalls != 1 {
		t.Errorf("List calls = %d, want 1", reg.listCalls)
	}
	if reg.getCalls != 0 {
		t.Errorf("Get calls = %d, want 0 (selection is List-only)", reg.getCalls)
	}
}

// panicMaterializer fails the test if any materializer method is called, proving
// DefaultAgentAccountID performs no live/billable probe on the selection path.
type panicMaterializer struct{ t *testing.T }

func (m *panicMaterializer) SupportsRotation(context.Context, string) (bool, error) {
	m.t.Fatalf("SupportsRotation must not be called on the selection path")
	return false, nil
}

func (m *panicMaterializer) MaterializeAgentAccount(context.Context, string) (map[string]string, error) {
	m.t.Fatalf("MaterializeAgentAccount must not be called on the selection path")
	return nil, nil
}

func TestDefaultAccountID_FallsBackToCoolingActiveAccount(t *testing.T) {
	now := time.Now()
	cooling := now.Add(30 * time.Minute)
	reg := &stubRegistry{accounts: []Meta{
		{ID: "a1", Provider: "claude", Status: "active", Health: "ok", Priority: 0, CoolingUntil: &cooling},
	}}
	r := NewResolver(reg, nil, zerolog.Nop())
	got, err := r.DefaultAgentAccountID(context.Background(), "claude", "", now)
	if err != nil {
		t.Fatalf("DefaultAgentAccountID: %v", err)
	}
	if got != "a1" {
		t.Fatalf("want a1 (cooling but active => managed, never unmanaged), got %q", got)
	}
}

func TestDefaultAccountID_PrefersHealthyOverFailedInFallback(t *testing.T) {
	now := time.Now()
	cooling := now.Add(time.Hour)
	reg := &stubRegistry{accounts: []Meta{
		{ID: "bad", Provider: "claude", Status: "active", Health: "failed", Priority: 0},
		{ID: "cool", Provider: "claude", Status: "active", Health: "ok", Priority: 5, CoolingUntil: &cooling},
	}}
	r := NewResolver(reg, nil, zerolog.Nop())
	got, _ := r.DefaultAgentAccountID(context.Background(), "claude", "", now)
	if got != "cool" {
		t.Fatalf("want cool (healthy-cooling beats failed), got %q", got)
	}
}

func TestDefaultAccountID_FallbackPrefersSoonestCooldown(t *testing.T) {
	now := time.Now()
	soon := now.Add(30 * time.Minute)
	late := now.Add(2 * time.Hour)
	// Same health tier (both healthy) and equal Priority so only the cooldown
	// discriminator can decide. IDs are chosen so the priority/LRU/id tie-break
	// (moreEligible) would pick "a-late": if the soonest-cooldown branch were
	// dropped, this test would bind "a-late" and fail.
	reg := &stubRegistry{accounts: []Meta{
		{ID: "a-late", Provider: "claude", Status: "active", Health: "ok", Priority: 5, CoolingUntil: &late},
		{ID: "z-soon", Provider: "claude", Status: "active", Health: "ok", Priority: 5, CoolingUntil: &soon},
	}}
	r := NewResolver(reg, nil, zerolog.Nop())
	got, err := r.DefaultAgentAccountID(context.Background(), "claude", "", now)
	if err != nil {
		t.Fatalf("DefaultAgentAccountID: %v", err)
	}
	if got != "z-soon" {
		t.Fatalf("want z-soon (soonest cooldown wins in tier-2), got %q", got)
	}
}

func TestDefaultAccountID_FallbackSoonestCooldownAmongFailed(t *testing.T) {
	now := time.Now()
	soon := now.Add(15 * time.Minute)
	late := now.Add(3 * time.Hour)
	// Both failed-health (same health tier) with equal Priority; the soonest
	// cooldown must still decide even in the failed tier. Lexical id would pick
	// "a-late", so binding "z-soon" proves the cooldown branch governs.
	reg := &stubRegistry{accounts: []Meta{
		{ID: "a-late", Provider: "claude", Status: "active", Health: "failed", Priority: 5, CoolingUntil: &late},
		{ID: "z-soon", Provider: "claude", Status: "active", Health: "failed", Priority: 5, CoolingUntil: &soon},
	}}
	r := NewResolver(reg, nil, zerolog.Nop())
	got, err := r.DefaultAgentAccountID(context.Background(), "claude", "", now)
	if err != nil {
		t.Fatalf("DefaultAgentAccountID: %v", err)
	}
	if got != "z-soon" {
		t.Fatalf("want z-soon (soonest cooldown wins among failed), got %q", got)
	}
}

func TestDefaultAccountID_AllDisabledFallsBackToUnmanaged(t *testing.T) {
	reg := &stubRegistry{accounts: []Meta{
		{ID: "d1", Provider: "claude", Status: "disabled", Health: "ok"},
	}}
	r := NewResolver(reg, nil, zerolog.Nop())
	got, _ := r.DefaultAgentAccountID(context.Background(), "claude", "", time.Now())
	if got != "" {
		t.Fatalf("want unmanaged for disabled-only provider, got %q", got)
	}
}

func TestDefaultAccountIDExcluding(t *testing.T) {
	now := time.Date(2026, 7, 5, 12, 0, 0, 0, time.UTC)

	t.Run("excludes-current", func(t *testing.T) {
		accounts := []Meta{
			{ID: "a", Provider: "claude", Status: "active", Health: "ok", Priority: 1},
			{ID: "b", Provider: "claude", Status: "active", Health: "ok", Priority: 5},
		}
		reg := &stubRegistry{accounts: accounts}
		r := NewResolver(reg, &stubMaterializer{}, zerolog.Nop())

		winner, err := r.DefaultAgentAccountID(context.Background(), "claude", "", now)
		if err != nil {
			t.Fatalf("DefaultAgentAccountID: %v", err)
		}
		if winner != "a" {
			t.Fatalf("DefaultAgentAccountID = %q, want a", winner)
		}

		other, err := r.DefaultAgentAccountIDExcluding(context.Background(), "claude", "", winner, now)
		if err != nil {
			t.Fatalf("DefaultAgentAccountIDExcluding: %v", err)
		}
		if other != "b" {
			t.Fatalf("DefaultAgentAccountIDExcluding(exclude=%q) = %q, want b", winner, other)
		}
	})

	t.Run("only-account-excluded-returns-system-default", func(t *testing.T) {
		reg := &stubRegistry{accounts: []Meta{
			{ID: "x", Provider: "claude", Status: "active", Health: "ok", Priority: 1},
		}}
		r := NewResolver(reg, &stubMaterializer{}, zerolog.Nop())

		got, err := r.DefaultAgentAccountIDExcluding(context.Background(), "claude", "", "x", now)
		if err != nil {
			t.Fatalf("DefaultAgentAccountIDExcluding: %v", err)
		}
		if got != SystemDefaultAgentAccountID {
			t.Fatalf("DefaultAgentAccountIDExcluding(only account excluded) = %q, want SystemDefaultAgentAccountID (%q)", got, SystemDefaultAgentAccountID)
		}
	})

	t.Run("empty-exclude-equivalent-to-DefaultAgentAccountID", func(t *testing.T) {
		accounts := []Meta{
			{ID: "a", Provider: "claude", Status: "active", Health: "ok", Priority: 5},
			{ID: "b", Provider: "claude", Status: "active", Health: "ok", Priority: 1},
			{ID: "c", Provider: "claude", Status: "active", Health: "ok", Priority: 3},
		}
		reg := &stubRegistry{accounts: accounts}
		r := NewResolver(reg, &stubMaterializer{}, zerolog.Nop())

		want, err := r.DefaultAgentAccountID(context.Background(), "claude", "", now)
		if err != nil {
			t.Fatalf("DefaultAgentAccountID: %v", err)
		}
		got, err := r.DefaultAgentAccountIDExcluding(context.Background(), "claude", "", "", now)
		if err != nil {
			t.Fatalf("DefaultAgentAccountIDExcluding: %v", err)
		}
		if got != want {
			t.Fatalf("DefaultAgentAccountIDExcluding(exclude=\"\") = %q, want %q (== DefaultAgentAccountID)", got, want)
		}
	})
}

func TestDefaultAccountIDNilRegistry(t *testing.T) {
	r := NewResolver(nil, nil, zerolog.Nop())
	got, err := r.DefaultAgentAccountID(context.Background(), "claude", "", time.Now())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "" {
		t.Fatalf("nil registry should yield empty, got %q", got)
	}
}

func TestResolveSpawnEnvAccountZeroShortCircuits(t *testing.T) {
	reg := &stubRegistry{accounts: []Meta{{ID: "a", Provider: "claude", Status: "active"}}}
	mat := &stubMaterializer{supports: true, env: map[string]string{"K": "V"}}
	r := NewResolver(reg, mat, zerolog.Nop())

	env, err := r.ResolveSpawnEnv(context.Background(), SystemDefaultAgentAccountID, "claude", time.Now())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if env != nil {
		t.Fatalf("account 0 should return nil env, got %v", env)
	}
	if reg.getCalls != 0 || reg.touchCalls != 0 {
		t.Fatalf("account 0 must not touch registry: get=%d touch=%d", reg.getCalls, reg.touchCalls)
	}
	if mat.supportsCalls != 0 || mat.materializeCall != 0 {
		t.Fatalf("account 0 must not touch materializer: supports=%d materialize=%d", mat.supportsCalls, mat.materializeCall)
	}
}

func TestResolveSpawnEnvBoundAccountMaterializes(t *testing.T) {
	now := time.Date(2026, 7, 5, 12, 0, 0, 0, time.UTC)
	reg := &stubRegistry{accounts: []Meta{{ID: "acct-1", Provider: "claude", Status: "active"}}}
	mat := &stubMaterializer{supports: true, env: map[string]string{"ANTHROPIC_API_KEY": "sk-x"}}
	r := NewResolver(reg, mat, zerolog.Nop())

	env, err := r.ResolveSpawnEnv(context.Background(), "acct-1", "claude", now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if env["ANTHROPIC_API_KEY"] != "sk-x" {
		t.Fatalf("expected materialized env, got %v", env)
	}
	if mat.materializeCall != 1 || mat.materializedID != "acct-1" {
		t.Fatalf("expected one materialize of acct-1, got calls=%d id=%q", mat.materializeCall, mat.materializedID)
	}
	if reg.touchCalls != 1 || reg.touchedID != "acct-1" {
		t.Fatalf("expected one TouchLastUsed of acct-1, got calls=%d id=%q", reg.touchCalls, reg.touchedID)
	}
	if !reg.touchedAt.Equal(now) {
		t.Fatalf("expected touch at %v, got %v", now, reg.touchedAt)
	}
}

func TestResolveSpawnEnvTouchErrorStillReturnsEnv(t *testing.T) {
	reg := &stubRegistry{
		accounts: []Meta{{ID: "acct-1", Provider: "claude", Status: "active"}},
		touchErr: errors.New("db down"),
	}
	mat := &stubMaterializer{supports: true, env: map[string]string{"K": "V"}}
	r := NewResolver(reg, mat, zerolog.Nop())

	env, err := r.ResolveSpawnEnv(context.Background(), "acct-1", "claude", time.Now())
	if err != nil {
		t.Fatalf("touch error must not fail resolution: %v", err)
	}
	if env["K"] != "V" {
		t.Fatalf("expected env despite touch error, got %v", env)
	}
}

// The four tests below used to pin the degrade-to-account-0 policy: each named
// a way a BOUND account's credentials could not be produced, and each asserted
// the spawn quietly continued on the agent CLI's ambient login. BOS-1142
// repealed that policy, so they are inverted here — same four situations, and
// the assertion is now that the resolver refuses. Their classification is what
// makes the refusals actionable: three of them KNOW the binding is unusable
// (invalid), one only knows it could not look (undetermined), and a fail-closed
// guard that cannot tell those apart reports an outage as a dead credential.

// TestResolveSpawnEnvNoRotationRefuses: the provider's runner cannot serve a
// managed account at all, so the answer IS known — invalid, not undetermined.
func TestResolveSpawnEnvNoRotationRefuses(t *testing.T) {
	reg := &stubRegistry{accounts: []Meta{{ID: "acct-1", Provider: "claude", Status: "active"}}}
	mat := &stubMaterializer{supports: false}
	r := NewResolver(reg, mat, zerolog.Nop())

	env, err := r.ResolveSpawnEnv(context.Background(), "acct-1", "claude", time.Now())
	if err == nil {
		t.Fatalf("no-rotation plugin must refuse a bound account, got env %v", env)
	}
	if env != nil {
		t.Fatalf("a refusal must carry no env, got %v", env)
	}
	if !IsInjectionInvalid(err) {
		t.Fatalf("outcome = %q, want %q", InjectionOutcomeOf(err), InjectionOutcomeInvalid)
	}
	if mat.materializeCall != 0 {
		t.Fatalf("no-rotation plugin must not materialize, got %d calls", mat.materializeCall)
	}
	if reg.touchCalls != 0 {
		t.Fatalf("a refusal must not touch last-used, got %d", reg.touchCalls)
	}
}

// TestResolveSpawnEnvRotationProbeFailureRefusesUndetermined pins the other
// half of the pairing above: the ANSWER "this runner has no rotation" is
// invalid, but the ERROR from asking is undetermined. The distinction is the
// whole point of the third outcome — a plugin that was restarting must not be
// reported to an operator as an account to re-authenticate.
//
// This assertion was vacuous until the materializer stopped collapsing
// non-Unimplemented RotationCapability failures into (false, nil): with the
// error erased upstream, every outage arrived here as !supports and this branch
// could not be reached however the resolver behaved.
func TestResolveSpawnEnvRotationProbeFailureRefusesUndetermined(t *testing.T) {
	probeErr := errors.New("rotation capability probe for provider \"claude\": plugin restarting")
	reg := &stubRegistry{accounts: []Meta{{ID: "acct-1", Provider: "claude", Status: "active"}}}
	mat := &stubMaterializer{supportsErr: probeErr}
	r := NewResolver(reg, mat, zerolog.Nop())

	env, err := r.ResolveSpawnEnv(context.Background(), "acct-1", "claude", time.Now())
	if err == nil {
		t.Fatalf("an undetermined rotation probe must refuse, got env %v", env)
	}
	if env != nil {
		t.Fatalf("a refusal must carry no env, got %v", env)
	}
	if !IsInjectionUndetermined(err) {
		t.Fatalf("outcome = %q, want %q", InjectionOutcomeOf(err), InjectionOutcomeUndetermined)
	}
	if IsInjectionInvalid(err) {
		t.Fatal("a failed capability probe must not be reported as an invalid credential")
	}
	if !errors.Is(err, probeErr) {
		t.Error("the probe failure must stay unwrappable for the daemon log")
	}
	if mat.materializeCall != 0 {
		t.Fatalf("an undetermined probe must not materialize, got %d calls", mat.materializeCall)
	}
	if reg.touchCalls != 0 {
		t.Fatalf("a refusal must not touch last-used, got %d", reg.touchCalls)
	}
}

// TestResolveSpawnEnvNilMaterializerRefusesUndetermined: a daemon wired without
// a materializer cannot answer the credential question for ANY account, so this
// says nothing about acct-1's credential — undetermined, and it must never be
// reported to an operator as a re-authenticate.
func TestResolveSpawnEnvNilMaterializerRefusesUndetermined(t *testing.T) {
	reg := &stubRegistry{accounts: []Meta{{ID: "acct-1", Provider: "claude", Status: "active"}}}
	r := NewResolver(reg, nil, zerolog.Nop())

	env, err := r.ResolveSpawnEnv(context.Background(), "acct-1", "claude", time.Now())
	if err == nil {
		t.Fatalf("nil materializer must refuse a bound account, got env %v", env)
	}
	if env != nil {
		t.Fatalf("a refusal must carry no env, got %v", env)
	}
	if !IsInjectionUndetermined(err) {
		t.Fatalf("outcome = %q, want %q", InjectionOutcomeOf(err), InjectionOutcomeUndetermined)
	}
	if IsInjectionInvalid(err) {
		t.Fatal("a missing materializer must not be reported as an invalid credential")
	}
}

// TestResolveSpawnEnvUnknownAccountRefuses: the binding names a row that does
// not exist. Previously this was the most dangerous degrade of the four — a
// stale or mistyped id silently ran on the ambient login.
func TestResolveSpawnEnvUnknownAccountRefuses(t *testing.T) {
	reg := &stubRegistry{accounts: nil}
	mat := &stubMaterializer{supports: true, env: map[string]string{"K": "V"}}
	r := NewResolver(reg, mat, zerolog.Nop())

	env, err := r.ResolveSpawnEnv(context.Background(), "ghost", "claude", time.Now())
	if err == nil {
		t.Fatalf("unknown account must refuse, got env %v", env)
	}
	if env != nil {
		t.Fatalf("a refusal must carry no env, got %v", env)
	}
	if !IsInjectionInvalid(err) {
		t.Fatalf("outcome = %q, want %q", InjectionOutcomeOf(err), InjectionOutcomeInvalid)
	}
	if mat.materializeCall != 0 {
		t.Fatalf("unknown account must not materialize, got %d", mat.materializeCall)
	}
}

// TestResolveSpawnEnvNilRegistryRefusesWithoutPanicking keeps the original
// no-panic guarantee and adds the policy: with no registry the resolver cannot
// look the binding up, which is undetermined, not a bad credential.
func TestResolveSpawnEnvNilRegistryRefusesWithoutPanicking(t *testing.T) {
	r := NewResolver(nil, &stubMaterializer{supports: true}, zerolog.Nop())
	env, err := r.ResolveSpawnEnv(context.Background(), "acct-1", "claude", time.Now())
	if err == nil {
		t.Fatalf("nil registry must refuse a bound account, got env %v", env)
	}
	if env != nil {
		t.Fatalf("a refusal must carry no env, got %v", env)
	}
	if !IsInjectionUndetermined(err) {
		t.Fatalf("outcome = %q, want %q", InjectionOutcomeOf(err), InjectionOutcomeUndetermined)
	}
}

// TestResolveSpawnEnvNilResolverStillDegrades is the boundary the repeal did
// NOT move: a resolver that was never constructed has no binding to honour, so
// it returns the account-0 shape rather than a refusal. Without this a daemon
// built without managed accounts could not spawn at all.
func TestResolveSpawnEnvNilResolverStillDegrades(t *testing.T) {
	var r *Resolver
	env, err := r.ResolveSpawnEnv(context.Background(), "acct-1", "claude", time.Now())
	if err != nil {
		t.Fatalf("a nil resolver must degrade, not refuse: %v", err)
	}
	if env != nil {
		t.Fatalf("nil resolver env = %v, want nil", env)
	}
}

func TestLabel(t *testing.T) {
	reg := &stubRegistry{accounts: []Meta{{ID: "acct-12345678abc", Provider: "claude", Label: "Work"}}}
	r := NewResolver(reg, nil, zerolog.Nop())

	if got, _ := r.Label(context.Background(), ""); got != UnmanagedLocalCredentialsLabel {
		t.Fatalf("empty id label = %q, want %q", got, UnmanagedLocalCredentialsLabel)
	}
	if got, _ := r.Label(context.Background(), "acct-12345678abc"); got != "Work" {
		t.Fatalf("known id label = %q, want Work", got)
	}
	// Unknown id falls back to short prefix, never empty.
	got, err := r.Label(context.Background(), "deadbeefcafebabe")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got == "" {
		t.Fatalf("unknown id label must not be empty")
	}
	if got != "deadbeef" {
		t.Fatalf("unknown id label = %q, want short prefix deadbeef", got)
	}
}

func TestLabelNilRegistryFallsBackToPrefix(t *testing.T) {
	r := NewResolver(nil, nil, zerolog.Nop())
	got, err := r.Label(context.Background(), "abcdef1234")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "abcdef12" {
		t.Fatalf("nil registry label = %q, want abcdef12", got)
	}
}

// TestResolveSpawnEnvForProbeSkipsOnlyLastUsed pins the read-only contract
// BOS-867's `boss session mcp` depends on: a diagnostic probe must derive the
// SAME environment a spawn does without advancing LastUsedAt, which is the LRU
// key DefaultAgentAccountID selects on — otherwise running a read-only command could
// change which account the NEXT session is handed.
//
// Both halves are asserted against ONE stub in ONE test on purpose: a broken
// resolver that touched nothing at all, or one that returned no env at all,
// would pass a probe-only assertion while being completely wrong. Requiring the
// spawn path to touch, the probe path not to, and both to return byte-identical
// env is what makes the assertion non-vacuous.
func TestResolveSpawnEnvForProbeSkipsOnlyLastUsed(t *testing.T) {
	now := time.Date(2026, 8, 12, 9, 0, 0, 0, time.UTC)
	reg := &stubRegistry{accounts: []Meta{{ID: "acct-1", Provider: "claude", Status: "active"}}}
	mat := &stubMaterializer{supports: true, env: map[string]string{"ANTHROPIC_API_KEY": "sk-x"}}
	r := NewResolver(reg, mat, zerolog.Nop())

	probeEnv, err := r.ResolveSpawnEnvForProbe(context.Background(), "acct-1", "claude", now)
	if err != nil {
		t.Fatalf("ResolveSpawnEnvForProbe: %v", err)
	}
	if reg.touchCalls != 0 {
		t.Fatalf("probe path called TouchLastUsed %d times, want 0: a read-only probe must not advance the account LRU key", reg.touchCalls)
	}
	// The probe still materializes — that IS what produces the env, so skipping
	// it would return an empty map and break byte-identity with the spawn path.
	if mat.materializeCall != 1 {
		t.Fatalf("probe path materialize calls = %d, want 1: materializing is what produces the env", mat.materializeCall)
	}
	if probeEnv["ANTHROPIC_API_KEY"] != "sk-x" {
		t.Fatalf("probe env = %v, want the materialized account env", probeEnv)
	}

	spawnEnv, err := r.ResolveSpawnEnv(context.Background(), "acct-1", "claude", now)
	if err != nil {
		t.Fatalf("ResolveSpawnEnv: %v", err)
	}
	if reg.touchCalls != 1 || reg.touchedID != "acct-1" || !reg.touchedAt.Equal(now) {
		t.Fatalf("spawn path TouchLastUsed = (calls=%d id=%q at=%v), want exactly one touch of acct-1 at %v — without this half the probe assertion above proves nothing",
			reg.touchCalls, reg.touchedID, reg.touchedAt, now)
	}
	if !maps.Equal(probeEnv, spawnEnv) {
		t.Fatalf("probe env %v differs from spawn env %v: the two must come from one shared body so a probe can never describe an environment the chat never sees", probeEnv, spawnEnv)
	}
}

// --- BOS-973: durable record of a credential-injection failure --------------

// recordingRegistry is a stubRegistry that ALSO implements the optional
// injectionHealthRecorder seam, so the resolver's type assertion succeeds.
type recordingRegistry struct {
	stubRegistry
	recorded    []string
	recordErr   error
	clearCalls  int
	clearedIDs  []string
	clearErr    error
	recordedIDs []string
}

func (r *recordingRegistry) RecordInjectionFailure(_ context.Context, id, reason string) error {
	r.recordedIDs = append(r.recordedIDs, id)
	r.recorded = append(r.recorded, reason)
	return r.recordErr
}

func (r *recordingRegistry) MarkInjectionFailureCleared(_ context.Context, id string) error {
	r.clearCalls++
	r.clearedIDs = append(r.clearedIDs, id)
	return r.clearErr
}

func newRecordingRegistry(accounts ...Meta) *recordingRegistry {
	return &recordingRegistry{stubRegistry: stubRegistry{accounts: accounts}}
}

func TestResolveSpawnEnvRecordsInjectionFailure(t *testing.T) {
	now := time.Date(2026, 7, 5, 12, 0, 0, 0, time.UTC)
	reg := newRecordingRegistry(Meta{ID: "a1", Provider: "codex", Status: "active", Health: "ok"})
	mat := &stubMaterializer{supports: true, materializeErr: errors.New("project codex base home: boom")}
	r := NewResolver(reg, mat, zerolog.Nop())

	env, err := r.ResolveSpawnEnv(context.Background(), "a1", "codex", now)
	// This comment used to read "the degrade POLICY is unchanged: the error is
	// still returned verbatim to the caller, which decides to fall back to the
	// ambient login." BOS-973 deliberately stopped short of changing that; this
	// revision IS that policy edit. The caller no longer decides to fall back,
	// because there is no fall back — the refusal is typed invalid and every
	// caller propagates it. The underlying materialize error stays reachable
	// through errors.Is (see TestResolveSpawnEnvWithoutRecorderIsUnchanged), so
	// context-cancellation checks downstream still see through the wrapper.
	if err == nil {
		t.Fatal("ResolveSpawnEnv: want the materialize error returned")
	}
	if !IsInjectionInvalid(err) {
		t.Fatalf("outcome = %q, want %q", InjectionOutcomeOf(err), InjectionOutcomeInvalid)
	}
	if env != nil {
		t.Fatalf("env = %v, want nil", env)
	}
	if len(reg.recorded) != 1 {
		t.Fatalf("recorded %d injection failures, want exactly 1", len(reg.recorded))
	}
	if reg.recordedIDs[0] != "a1" {
		t.Errorf("recorded against %q, want %q", reg.recordedIDs[0], "a1")
	}
	if !strings.Contains(reg.recorded[0], "project codex base home: boom") {
		t.Errorf("recorded reason = %q, want the materialize error text", reg.recorded[0])
	}
	if reg.clearCalls != 0 {
		t.Errorf("clear called %d times on the failure path, want 0", reg.clearCalls)
	}
}

// ctxObservingRegistry models what a real store does: its write runs through
// ExecContext, so an already-cancelled context fails the UPDATE outright. The
// stub recordingRegistry ignores ctx entirely and therefore cannot catch a
// regression here.
type ctxObservingRegistry struct {
	stubRegistry
	recorded  []string
	recordErr error
}

func (r *ctxObservingRegistry) RecordInjectionFailure(ctx context.Context, _, reason string) error {
	if err := ctx.Err(); err != nil {
		r.recordErr = err
		return err
	}
	r.recorded = append(r.recorded, reason)
	return nil
}

func (r *ctxObservingRegistry) MarkInjectionFailureCleared(ctx context.Context, _ string) error {
	return ctx.Err()
}

// A cancelled spawn is the failure class most likely to strand an operator with
// no signal: the materialize error IS a context error, so a health write that
// inherited the spawn's ctx would be guaranteed to fail and be swallowed as a
// WARN — reproducing the BOS-973 silent degrade precisely where it hurts. The
// write is detached with context.WithoutCancel so it survives.
func TestResolveSpawnEnvRecordsInjectionFailureOnCancelledSpawn(t *testing.T) {
	now := time.Date(2026, 7, 5, 12, 0, 0, 0, time.UTC)
	reg := &ctxObservingRegistry{stubRegistry: stubRegistry{
		accounts: []Meta{{ID: "a1", Provider: "codex", Status: "active", Health: "ok"}},
	}}
	mat := &stubMaterializer{supports: true, materializeErr: context.Canceled}
	r := NewResolver(reg, mat, zerolog.Nop())

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the spawn is already gone by the time materialize reports it

	if _, err := r.ResolveSpawnEnv(ctx, "a1", "codex", now); err == nil {
		t.Fatal("ResolveSpawnEnv: want the materialize error returned")
	}
	if reg.recordErr != nil {
		t.Fatalf("health write saw a cancelled context (%v); it must be detached via context.WithoutCancel", reg.recordErr)
	}
	if len(reg.recorded) != 1 {
		t.Fatalf("recorded %d injection failures on a cancelled spawn, want exactly 1", len(reg.recorded))
	}
}

// The probe is a read-only diagnostic. health is a rotation-selection key
// (rotation.isSelectable), exactly like the LastUsedAt the probe already
// refuses to skew, so the probe must write no health record at all.
func TestResolveSpawnEnvForProbeRecordsNothing(t *testing.T) {
	now := time.Date(2026, 7, 5, 12, 0, 0, 0, time.UTC)
	reg := newRecordingRegistry(Meta{ID: "a1", Provider: "codex", Status: "active", Health: "ok"})
	mat := &stubMaterializer{supports: true, materializeErr: errors.New("boom")}
	r := NewResolver(reg, mat, zerolog.Nop())

	if _, err := r.ResolveSpawnEnvForProbe(context.Background(), "a1", "codex", now); err == nil {
		t.Fatal("ResolveSpawnEnvForProbe: want the materialize error returned")
	}
	if len(reg.recorded) != 0 {
		t.Errorf("probe recorded %d injection failures, want 0", len(reg.recorded))
	}
	if reg.clearCalls != 0 {
		t.Errorf("probe called clear %d times, want 0", reg.clearCalls)
	}
}

func TestResolveSpawnEnvClearsInjectionFailureOnSuccess(t *testing.T) {
	now := time.Date(2026, 7, 5, 12, 0, 0, 0, time.UTC)
	reg := newRecordingRegistry(Meta{ID: "a1", Provider: "codex", Status: "active", Health: "failed"})
	mat := &stubMaterializer{supports: true, env: map[string]string{"CODEX_HOME": "/tmp/a1"}}
	r := NewResolver(reg, mat, zerolog.Nop())

	env, err := r.ResolveSpawnEnv(context.Background(), "a1", "codex", now)
	if err != nil {
		t.Fatalf("ResolveSpawnEnv: %v", err)
	}
	if env["CODEX_HOME"] != "/tmp/a1" {
		t.Fatalf("env = %v, want the materialized overlay", env)
	}
	if reg.clearCalls != 1 {
		t.Fatalf("clear called %d times, want exactly 1", reg.clearCalls)
	}
	if reg.clearedIDs[0] != "a1" {
		t.Errorf("cleared %q, want %q", reg.clearedIDs[0], "a1")
	}
	if len(reg.recorded) != 0 {
		t.Errorf("recorded %d injection failures on the success path, want 0", len(reg.recorded))
	}
}

// A registry that does NOT implement the optional seam must behave exactly as
// it did before BOS-973 — the resolver's existing nil-dependency discipline.
func TestResolveSpawnEnvWithoutRecorderIsUnchanged(t *testing.T) {
	now := time.Date(2026, 7, 5, 12, 0, 0, 0, time.UTC)
	reg := &stubRegistry{accounts: []Meta{{ID: "a1", Provider: "codex", Status: "active", Health: "ok"}}}
	wantErr := errors.New("boom")
	mat := &stubMaterializer{supports: true, materializeErr: wantErr}
	r := NewResolver(reg, mat, zerolog.Nop())

	env, err := r.ResolveSpawnEnv(context.Background(), "a1", "codex", now)
	if !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	if env != nil {
		t.Fatalf("env = %v, want nil", env)
	}

	// …and the success path stays clean too.
	mat.materializeErr = nil
	mat.env = map[string]string{"CODEX_HOME": "/tmp/a1"}
	if _, err := r.ResolveSpawnEnv(context.Background(), "a1", "codex", now); err != nil {
		t.Fatalf("ResolveSpawnEnv without recorder: %v", err)
	}
}

// A failing health write must never turn a degradable resolve into a different
// error: the caller's degrade policy keys on the materialize error.
func TestResolveSpawnEnvRecordErrorDoesNotMaskMaterializeError(t *testing.T) {
	now := time.Date(2026, 7, 5, 12, 0, 0, 0, time.UTC)
	reg := newRecordingRegistry(Meta{ID: "a1", Provider: "codex", Status: "active", Health: "ok"})
	reg.recordErr = errors.New("db is down")
	reg.clearErr = errors.New("db is down")
	wantErr := errors.New("materialize boom")
	mat := &stubMaterializer{supports: true, materializeErr: wantErr}
	r := NewResolver(reg, mat, zerolog.Nop())

	if _, err := r.ResolveSpawnEnv(context.Background(), "a1", "codex", now); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want the materialize error %v", err, wantErr)
	}

	mat.materializeErr = nil
	mat.env = map[string]string{"CODEX_HOME": "/tmp/a1"}
	if _, err := r.ResolveSpawnEnv(context.Background(), "a1", "codex", now); err != nil {
		t.Fatalf("a failing clear must not fail the resolve: %v", err)
	}
}

// --- BOS-1141: durable auth-invalid state gates selection -------------------

// TestDefaultAccountIDSkipsAuthInvalid proves a confirmed auth-invalid managed
// Codex account is removed from BOTH selection tiers — including the cooling
// fallback tier, which otherwise accepts an account in any health.
func TestDefaultAccountIDSkipsAuthInvalid(t *testing.T) {
	now := time.Date(2026, 9, 4, 12, 0, 0, 0, time.UTC)
	fresh := now.Add(-time.Minute)
	cooling := now.Add(time.Hour)

	t.Run("preferred tier", func(t *testing.T) {
		reg := &stubRegistry{accounts: []Meta{
			// "bad" outranks "good" on every ordinary tie-breaker, so only the
			// auth-invalid guard can keep it from being selected.
			{ID: "bad", Provider: "codex", Status: "active", Health: "ok", Priority: 1, LastUsedAt: ptrTime(fresh), AuthInvalid: true},
			{ID: "good", Provider: "codex", Status: "active", Health: "ok", Priority: 100, LastUsedAt: ptrTime(fresh)},
		}}
		r := NewResolver(reg, nil, zerolog.Nop())
		got, err := r.DefaultAgentAccountID(context.Background(), "codex", "", now)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "good" {
			t.Fatalf("selected %q, want the healthy account despite its worse priority", got)
		}
	})

	t.Run("fallback tier", func(t *testing.T) {
		reg := &stubRegistry{accounts: []Meta{
			{ID: "bad", Provider: "codex", Status: "active", Health: "ok", CoolingUntil: ptrTime(cooling), AuthInvalid: true},
		}}
		r := NewResolver(reg, nil, zerolog.Nop())
		got, err := r.DefaultAgentAccountID(context.Background(), "codex", "", now)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != SystemDefaultAgentAccountID {
			t.Fatalf("selected %q, want the system default; an auth-invalid account must not be the cooling fallback", got)
		}
	})
}

// TestDefaultAccountIDTransientStateStaysEligible is AC-5's eligibility half:
// only a confirmed auth failure benches an account, so a transient result
// leaves the account selectable.
func TestDefaultAccountIDTransientStateStaysEligible(t *testing.T) {
	now := time.Date(2026, 9, 4, 12, 0, 0, 0, time.UTC)
	reg := &stubRegistry{accounts: []Meta{
		{ID: "acct-1", Provider: "codex", Status: "active", Health: "ok", LastUsedAt: ptrTime(now.Add(-time.Minute))},
	}}
	r := NewResolver(reg, nil, zerolog.Nop())
	got, err := r.DefaultAgentAccountID(context.Background(), "codex", "", now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "acct-1" {
		t.Fatalf("selected %q, want acct-1; a transient verification must not bench an account", got)
	}
}

// TestResolveSpawnEnvRejectsAuthInvalidBeforeMaterializing is AC-4's
// "prevents selection before worktree creation": the resolver refuses the
// bound account without ever reaching the materializer, so no credential is
// written into a worktree for a credential known to be dead.
func TestResolveSpawnEnvRejectsAuthInvalidBeforeMaterializing(t *testing.T) {
	reg := &stubRegistry{accounts: []Meta{
		{ID: "acct-1", Provider: "codex", Status: "active", Health: "ok", AuthInvalid: true},
	}}
	mat := &stubMaterializer{supports: true, env: map[string]string{"CODEX_HOME": "/tmp/x"}}
	r := NewResolver(reg, mat, zerolog.Nop())

	env, err := r.ResolveSpawnEnv(context.Background(), "acct-1", "codex", time.Now())
	// BOS-1141 refused this account by returning nil env; BOS-1142 makes the
	// refusal explicit so the caller cannot mistake it for account 0. The
	// classification is invalid: verification CONFIRMED the credential is dead,
	// which is exactly the case whose remedy is re-authentication.
	if err == nil {
		t.Fatalf("auth-invalid account must refuse, got env %v", env)
	}
	if !IsInjectionInvalid(err) {
		t.Fatalf("outcome = %q, want %q", InjectionOutcomeOf(err), InjectionOutcomeInvalid)
	}
	if env != nil {
		t.Fatalf("auth-invalid account must not produce spawn env, got %v", env)
	}
	if mat.materializeCall != 0 {
		t.Fatalf("auth-invalid account must be refused before materializing, got %d calls", mat.materializeCall)
	}
	if mat.supportsCalls != 0 {
		t.Fatalf("auth-invalid account must be refused before probing rotation support, got %d calls", mat.supportsCalls)
	}
	if reg.touchCalls != 0 {
		t.Fatalf("a refusal must not touch last-used, got %d", reg.touchCalls)
	}
}

// TestResolveSpawnEnvAllowsAccountWithoutAuthInvalid is the negative control
// for the guard above.
func TestResolveSpawnEnvAllowsAccountWithoutAuthInvalid(t *testing.T) {
	reg := &stubRegistry{accounts: []Meta{
		{ID: "acct-1", Provider: "codex", Status: "active", Health: "ok"},
	}}
	mat := &stubMaterializer{supports: true, env: map[string]string{"CODEX_HOME": "/tmp/x"}}
	r := NewResolver(reg, mat, zerolog.Nop())

	env, err := r.ResolveSpawnEnv(context.Background(), "acct-1", "codex", time.Now())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if env["CODEX_HOME"] != "/tmp/x" {
		t.Fatalf("expected materialized env, got %v", env)
	}
}

// A materialize failure that never reached a verdict must refuse the spawn as
// undetermined, not invalid. Both outcomes fail closed, so the spawn is refused
// either way and no test here relaxes that; what differs is what the operator is
// told. "invalid" means "re-authenticate this credential", and sending that for
// a plugin restart or an expired deadline is the BOS-881 collapse — it points a
// human at a credential nothing ever looked at.
//
// The transport-shaped causes arrive already wrapped with
// ErrInjectionUndetermined by accountwiring, which is the layer holding the gRPC
// status; the grpc-code half of this contract is pinned in that package's
// TestMaterializeAccountMarksTransportFailuresUndetermined. Context errors are
// listed separately because the caller's own context can raise them without ever
// crossing that layer.
func TestResolveSpawnEnvUndeterminedMaterializeFailure(t *testing.T) {
	now := time.Date(2026, 7, 5, 12, 0, 0, 0, time.UTC)

	credentialShaped := errors.New("provider rejected the stored credential")

	tests := []struct {
		name  string
		cause error
		// want reads as the operator-facing verdict, and each case asserts BOTH
		// predicates: a bug that returned an outcome matching neither, or an
		// error that was not an *InjectionError at all, would satisfy a
		// single-sided assertion.
		wantUndetermined bool
	}{
		{
			name:             "wrapped sentinel from the wiring layer",
			cause:            fmt.Errorf("plugin MaterializeAgentAccount: %w: %w", ErrInjectionUndetermined, errors.New("agent \"codex\" is not currently loaded")),
			wantUndetermined: true,
		},
		{
			name:             "bare sentinel",
			cause:            ErrInjectionUndetermined,
			wantUndetermined: true,
		},
		{
			name:             "spawn context cancelled",
			cause:            context.Canceled,
			wantUndetermined: true,
		},
		{
			name:             "spawn context deadline exceeded",
			cause:            fmt.Errorf("materialize codex account: %w", context.DeadlineExceeded),
			wantUndetermined: true,
		},
		{
			// Negative control. Without this the test would pass just as well
			// against a resolver that called EVERY materialize failure
			// undetermined, which would reopen the opposite half of BOS-1142:
			// a genuinely dead credential reported as "could not evaluate"
			// never prompts the operator to re-authenticate.
			name:             "credential-shaped failure stays invalid",
			cause:            credentialShaped,
			wantUndetermined: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reg := newRecordingRegistry(Meta{ID: "a1", Provider: "codex", Status: "active", Health: "ok"})
			mat := &stubMaterializer{supports: true, materializeErr: tc.cause}
			r := NewResolver(reg, mat, zerolog.Nop())

			env, err := r.ResolveSpawnEnv(context.Background(), "a1", "codex", now)
			if err == nil {
				t.Fatal("ResolveSpawnEnv: want the spawn refused, got nil error")
			}
			// Fail-closed is the invariant both outcomes share: an undetermined
			// refusal must not hand back an env that would spawn on the ambient
			// login, which is the degrade this whole branch closes.
			if env != nil {
				t.Fatalf("ResolveSpawnEnv returned env %v on a refusal; must be nil", env)
			}
			if got := IsInjectionUndetermined(err); got != tc.wantUndetermined {
				t.Errorf("IsInjectionUndetermined = %v, want %v (err: %v)", got, tc.wantUndetermined, err)
			}
			if got := IsInjectionInvalid(err); got != !tc.wantUndetermined {
				t.Errorf("IsInjectionInvalid = %v, want %v (err: %v)", got, !tc.wantUndetermined, err)
			}
			// The cause must stay reachable through Unwrap: callers already
			// match on context cancellation through this error.
			if !errors.Is(err, tc.cause) {
				t.Errorf("errors.Is(err, cause) = false; the underlying cause must survive wrapping")
			}
		})
	}
}

// recordInjectionFailure tracks whether injection WORKED, which is a different
// question from whether the credential is GOOD. It must therefore fire on the
// undetermined arm too — and be withdrawn on the next success — or an operator
// surface would show a bound account as cleanly injecting while every spawn on
// it was being refused.
func TestResolveSpawnEnvRecordsInjectionFailureWhenUndetermined(t *testing.T) {
	now := time.Date(2026, 7, 5, 12, 0, 0, 0, time.UTC)
	reg := newRecordingRegistry(Meta{ID: "a1", Provider: "codex", Status: "active", Health: "ok"})
	mat := &stubMaterializer{supports: true, materializeErr: ErrInjectionUndetermined}
	r := NewResolver(reg, mat, zerolog.Nop())

	err := func() error {
		_, err := r.ResolveSpawnEnv(context.Background(), "a1", "codex", now)
		return err
	}()
	if !IsInjectionUndetermined(err) {
		t.Fatalf("precondition: want an undetermined refusal, got %v", err)
	}
	if len(reg.recorded) != 1 {
		t.Fatalf("recorded %d injection failures on an undetermined refusal, want exactly 1", len(reg.recorded))
	}
}

// TestResolveSpawnEnvEmptyMaterializationRefusesUndetermined covers the shape a
// materializer reaches when a dependency is missing rather than broken: it
// returns no error at all, and no environment either. Read literally that is
// "materialization succeeded and this account needs nothing", so the resolver
// used to clear the injection failure, touch the LRU timestamp, and hand the
// spawn an empty env — which the agent CLI serves from its ambient login while
// every surface still reports the account as bound. It is the BOS-973 degrade
// reached without any error being returned, which is why the resolver refuses
// an empty env on its own rather than trusting the seam's implementations.
func TestResolveSpawnEnvEmptyMaterializationRefusesUndetermined(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
	}{
		{name: "nil_env", env: nil},
		{name: "empty_env", env: map[string]string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := newRecordingRegistry(Meta{ID: "acct-1", Provider: "claude", Status: "active"})
			mat := &stubMaterializer{supports: true, env: tc.env}
			r := NewResolver(reg, mat, zerolog.Nop())

			env, err := r.ResolveSpawnEnv(context.Background(), "acct-1", "claude", time.Now())
			if err == nil {
				t.Fatalf("an empty materialization must refuse, got env %v", env)
			}
			if env != nil {
				t.Fatalf("a refusal must carry no env, got %v", env)
			}
			// Undetermined, not invalid: nothing on this path examined the
			// credential, so re-authenticating is not the remedy.
			if !IsInjectionUndetermined(err) {
				t.Fatalf("outcome = %q, want %q", InjectionOutcomeOf(err), InjectionOutcomeUndetermined)
			}
			if IsInjectionInvalid(err) {
				t.Fatal("an empty materialization must not be reported as an invalid credential")
			}
			// The two writes the old fall-through performed are the reason this
			// degrade was invisible: clearing the failure erased the previous
			// round's evidence, and touching last-used made the account look
			// freshly exercised.
			if reg.clearCalls != 0 {
				t.Errorf("clear called %d times on the refusal path, want 0", reg.clearCalls)
			}
			if reg.touchCalls != 0 {
				t.Errorf("TouchLastUsed called %d times on the refusal path, want 0", reg.touchCalls)
			}
			if len(reg.recorded) != 1 {
				t.Fatalf("recorded %d injection failures, want 1", len(reg.recorded))
			}
		})
	}
}

func TestDefaultConsumeFirst_Accounts_AC6_AC7(t *testing.T) {
	now := time.Now()
	soon, later := now.Add(2*24*time.Hour), now.Add(4*24*time.Hour)
	tests := []struct {
		name      string
		a, b      Meta
		threshold float64
		want      string
	}{
		{name: "soonest weekly reset bucket", a: Meta{Util7d: .6, Reset7d: &soon}, b: Meta{Util7d: .2, Reset7d: &later}, want: "a"},
		{name: "same bucket behind pace", a: Meta{Util7d: .40, Reset7d: ptrTime(now.Add(120 * time.Hour))}, b: Meta{Util7d: .10, Reset7d: ptrTime(now.Add(121 * time.Hour))}, want: "b"},
		{name: "stranded weekly quota remains usable", a: Meta{Util7d: .83, Util5h: .30, Reset7d: ptrTime(now.Add(24 * time.Hour))}, b: Meta{Util7d: .08, Reset7d: ptrTime(now.Add(120 * time.Hour))}, want: "a"},
		{name: "priority", a: Meta{Priority: 1, Reset7d: &soon}, b: Meta{Reset7d: &later}, want: "b"},
		{name: "threshold", a: Meta{Util5h: .92, Reset5h: &soon, Reset7d: &soon}, b: Meta{Util5h: .3, Reset7d: &later}, want: "b"},
		{name: "all threshold earliest recovery", a: Meta{Util5h: .92, Reset5h: &later}, b: Meta{Util5h: .95, Reset5h: &soon}, want: "b"},
		{name: "custom threshold", a: Meta{Util5h: .86, Reset5h: &soon, Reset7d: &soon}, b: Meta{Util5h: .3, Reset7d: &later}, threshold: .85, want: "b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.a.ID = "a"
			tt.b.ID = "b"
			for _, a := range []*Meta{&tt.a, &tt.b} {
				a.Provider = "claude"
				a.Status = "active"
				a.Health = "ok"
				a.UsageFetchedAt = &now
			}
			r := NewResolver(&stubRegistry{accounts: []Meta{tt.a, tt.b}}, nil, zerolog.Nop(), WithProactive5hThreshold(tt.threshold))
			got, err := r.DefaultAgentAccountID(context.Background(), "claude", "", now)
			if err != nil || got != tt.want {
				t.Fatalf("got %q %v want %q", got, err, tt.want)
			}
		})
	}
}

func TestDefaultAccountModelWindows_Accounts_AC11(t *testing.T) {
	now := time.Now()
	soon, later := now.Add(time.Hour), now.Add(2*time.Hour)
	a := Meta{ID: "a", Provider: "claude", Status: "active", Health: "ok", UsageFetchedAt: &now, Util7d: .3, ModelWindows: []domain.UsageModelWindow{{ModelName: "Fable", Util: 1, ResetsAt: &later}}}
	b := a
	b.ID = "b"
	b.Priority = 1
	b.ModelWindows = nil
	reg := &stubRegistry{accounts: []Meta{a, b}}
	r := NewResolver(reg, nil, zerolog.Nop())
	for _, tc := range []struct{ model, want string }{{"claude-fable-5", "b"}, {"opus", "a"}, {"", "a"}, {"fableish", "a"}} {
		got, err := r.DefaultAgentAccountID(context.Background(), "claude", tc.model, now)
		if err != nil || got != tc.want {
			t.Errorf("%s got %s err %v want %s", tc.model, got, err, tc.want)
		}
	}
	b.ModelWindows = []domain.UsageModelWindow{{ModelName: "Fable", Util: 1, ResetsAt: &soon}}
	reg.accounts = []Meta{a, b}
	got, err := r.DefaultAgentAccountID(context.Background(), "claude", "fable", now)
	if err != nil || got != "b" {
		t.Fatalf("recovery got %s %v, want b", got, err)
	}
	stale := now.Add(-time.Hour)
	a.UsageFetchedAt = &stale
	reg.accounts = []Meta{a, b}
	got, err = r.DefaultAgentAccountID(context.Background(), "claude", "fable", now)
	if err != nil || got != "a" {
		t.Fatalf("stale got %s %v, want a", got, err)
	}
}

func TestDefaultConsumeFirstBurstAlternates(t *testing.T) {
	now := time.Now()
	reset := now.Add(120 * time.Hour)
	reg := &stubRegistry{accounts: []Meta{
		{ID: "a", Provider: "claude", Status: "active", Health: "ok", UsageFetchedAt: &now, Util7d: .10, Reset7d: &reset},
		{ID: "b", Provider: "claude", Status: "active", Health: "ok", UsageFetchedAt: &now, Util7d: .12, Reset7d: &reset},
	}}
	r := NewResolver(reg, nil, zerolog.Nop())
	for i, want := range []string{"a", "b", "a", "b", "a"} {
		at := now.Add(time.Duration(i) * time.Second)
		got, err := r.DefaultAgentAccountID(context.Background(), "claude", "", at)
		if err != nil || got != want {
			t.Fatalf("bind %d got %s %v want %s", i, got, err, want)
		}
		// The spawn path records last use after binding; no usage probe changes.
		if err := reg.TouchLastUsed(context.Background(), got, at); err != nil {
			t.Fatal(err)
		}
		for j := range reg.accounts {
			if reg.accounts[j].ID == got {
				reg.accounts[j].LastUsedAt = ptrTime(at)
			}
		}
	}
}

func TestDefaultAccountIDNeverPicksAThirdPartyProfile_Accounts_AC301502(t *testing.T) {
	now := time.Date(2026, 9, 4, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name     string
		accounts []Meta
		want     string
	}{
		{
			name: "an Anthropic account wins despite worse priority",
			accounts: []Meta{
				{ID: "ds", Provider: "claude", Status: "active", Health: "ok", Priority: 1, UpstreamName: "deepseek"},
				{ID: "work", Provider: "claude", Status: "active", Health: "ok", Priority: 100},
			},
			want: "work",
		},
		{
			name: "with only profiles the system default applies",
			accounts: []Meta{
				{ID: "ds", Provider: "claude", Status: "active", Health: "ok", Priority: 1, UpstreamName: "deepseek"},
			},
			want: SystemDefaultAgentAccountID,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := NewResolver(&stubRegistry{accounts: tc.accounts}, nil, zerolog.Nop())
			got, err := r.DefaultAgentAccountID(context.Background(), "claude", "", now)
			if err != nil {
				t.Fatalf("DefaultAgentAccountID: %v", err)
			}
			if got != tc.want {
				t.Fatalf("selected %q, want %q", got, tc.want)
			}
		})
	}
}
