package rotation

import (
	"context"
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"
)

// inDeepseek puts an account in the third-party "deepseek" pool.
func inDeepseek(a *domain.AgentAccount) *domain.AgentAccount {
	a.UpstreamName = "deepseek"
	return a
}

func TestDecide_RotatesOnlyWithinTheCappedAccountsPool_Accounts_AC301502(t *testing.T) {
	ok := domain.AgentAccountHealthOK
	active := domain.AgentAccountStatusActive
	cases := []struct {
		name   string
		accts  []*domain.AgentAccount
		capped string
		want   string // "" ⇒ no rotation target
	}{
		{
			name: "deepseek rotates to the other deepseek key",
			accts: []*domain.AgentAccount{
				inDeepseek(mkAcct("ds-1", 0, ok, active, nil, tp(0))),
				mkAcct("anthropic-1", 1, ok, active, nil, tp(-3*time.Hour)),
				inDeepseek(mkAcct("ds-2", 2, ok, active, nil, tp(-1*time.Hour))),
			},
			capped: "ds-1", want: "ds-2",
		},
		{
			name: "deepseek never falls back to an idle Anthropic account",
			accts: []*domain.AgentAccount{
				inDeepseek(mkAcct("ds-1", 0, ok, active, nil, tp(0))),
				mkAcct("anthropic-1", 1, ok, active, nil, tp(-3*time.Hour)),
			},
			capped: "ds-1", want: "",
		},
		{
			name: "Anthropic never falls over to a third-party key",
			accts: []*domain.AgentAccount{
				mkAcct("anthropic-1", 0, ok, active, nil, tp(0)),
				inDeepseek(mkAcct("ds-1", 1, ok, active, nil, tp(-3*time.Hour))),
			},
			capped: "anthropic-1", want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngineForTest(newFakeStore(tc.accts...))
			out, err := eng.Decide(context.Background(), Signal{
				Provider: claude, CappedAccountID: tc.capped, Kind: UsageLimited, RotationCapable: true,
			})
			if err != nil {
				t.Fatalf("Decide: %v", err)
			}
			got := ""
			if out.NextAccount != nil {
				got = out.NextAccount.ID
			}
			if got != tc.want {
				t.Fatalf("next account = %q (kind %v), want %q", got, out.Kind, tc.want)
			}
		})
	}
}

// A removed account leaves its sessions bound to an id with no row, so its pool
// is unknown. Choosing from the Anthropic pool would replay a third-party
// session's request to Anthropic.
func TestDecide_RemovedCappedAccountRotatesNowhere_Accounts_AC301502(t *testing.T) {
	ok := domain.AgentAccountHealthOK
	active := domain.AgentAccountStatusActive
	eng := newEngineForTest(newFakeStore(
		mkAcct("anthropic-1", 0, ok, active, nil, tp(-3*time.Hour)),
		inDeepseek(mkAcct("ds-1", 1, ok, active, nil, tp(-3*time.Hour))),
	))
	for _, kind := range []SignalKind{UsageLimited, AuthInvalidated} {
		out, err := eng.Decide(context.Background(), Signal{
			Provider: claude, CappedAccountID: "ds-removed", Kind: kind, RotationCapable: true, SuppressCooldown: true, SuppressHealthFail: true,
		})
		if err != nil {
			t.Fatalf("Decide(%v): %v", kind, err)
		}
		if out.NextAccount != nil {
			t.Fatalf("Decide(%v) chose %s, want no account for a capped account that is gone", kind, out.NextAccount.ID)
		}
	}
	chosen, err := eng.SelectProactiveCandidate(context.Background(), claude, "", "ds-removed",
		map[string]domain.UsageSnapshot{"anthropic-1": {Util7d: 0.1}, "ds-1": {Util7d: 0.1}}, 1)
	if err != nil {
		t.Fatalf("SelectProactiveCandidate: %v", err)
	}
	if chosen != nil {
		t.Fatalf("proactive chose %s, want none for a bound account that is gone", chosen.ID)
	}
}

func TestSelectProactiveCandidate_StaysInTheBoundAccountsPool(t *testing.T) {
	ok := domain.AgentAccountHealthOK
	active := domain.AgentAccountStatusActive
	store := newFakeStore(
		inDeepseek(mkAcct("ds-1", 0, ok, active, nil, tp(0))),
		mkAcct("anthropic-1", 1, ok, active, nil, tp(-1*time.Hour)),
	)
	eng := newEngineForTest(store)

	chosen, err := eng.SelectProactiveCandidate(context.Background(), claude, "", "ds-1",
		map[string]domain.UsageSnapshot{"ds-1": {Util7d: 0.85}, "anthropic-1": {Util7d: 0.1}}, 1)
	if err != nil {
		t.Fatalf("SelectProactiveCandidate: %v", err)
	}
	if chosen != nil {
		t.Fatalf("chosen = %s, want none (the only idle account is in another pool)", chosen.ID)
	}
}
