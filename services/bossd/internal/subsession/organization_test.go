package subsession

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// scopeSource answers lookups for a test: repo "c" is another organization.
type scopeSource struct {
	lookups atomic.Int32
	changes atomic.Int32
	offline atomic.Bool
	// block, when set, holds every lookup until it is closed.
	block chan struct{}
}

func (f *scopeSource) scopes() *OrganizationScopes {
	return &OrganizationScopes{
		Lookup: func(_ context.Context, repoID string) (string, error) {
			f.lookups.Add(1)
			if f.block != nil {
				<-f.block
			}
			if f.offline.Load() {
				return "", errors.New("offline")
			}
			if repoID == "c" {
				return "org:2", nil
			}
			return "org:1", nil
		},
		Changed: func() { f.changes.Add(1) },
	}
}

func TestOrganizationScopesNeverWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := &scopeSource{block: make(chan struct{})}
		rows := memory{row("o", repo("a")), row("child", repo("b"), child("o"))}
		r := &Resolver{Sessions: rows, SameOrganization: source.scopes().SameOrganization}

		start := time.Now()
		for range 3 {
			if got := r.NewPass().Place(t.Context(), rows[1]); got != (Placement{}) {
				t.Fatalf("Place = %+v while the organization is unknown", got)
			}
		}
		synctest.Wait()
		if waited := time.Since(start); waited != 0 {
			t.Errorf("Place waited %v for a lookup", waited)
		}
		if n := source.lookups.Load(); n != 2 {
			t.Errorf("lookups = %d, want one per repo while it is in flight", n)
		}

		close(source.block)
		synctest.Wait()
		if got := r.NewPass().Place(t.Context(), rows[1]); got != (Placement{SessionID: "o"}) {
			t.Errorf("Place = %+v once the organization is known", got)
		}
		if n := source.changes.Load(); n != 2 {
			t.Errorf("changes = %d, want one per repo's first answer", n)
		}
	})
}

func TestOrganizationScopesKeepTheLastGoodAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := &scopeSource{}
		scopes := source.scopes()
		ask := func(a, b string) bool {
			got := scopes.SameOrganization(t.Context(), a, b)
			synctest.Wait()
			return got
		}
		ask("a", "b")
		ask("a", "c")
		if !ask("a", "b") || ask("a", "c") {
			t.Fatal("want a and b in one organization and c in another")
		}

		lookups, changes := source.lookups.Load(), source.changes.Load()
		ask("a", "b")
		if source.lookups.Load() != lookups {
			t.Error("a fresh answer was looked up again")
		}

		source.offline.Store(true)
		time.Sleep(organizationScopeTTL)
		ask("a", "b")
		if source.lookups.Load() == lookups {
			t.Fatal("a stale answer was never refreshed")
		}
		if !ask("a", "b") {
			t.Error("a failed refresh dropped the last good answer")
		}
		if source.changes.Load() != changes {
			t.Error("a failed refresh reported a change")
		}

		// A repo never answered shares no organization, itself included.
		ask("d", "d")
		synctest.Wait()
		if ask("d", "d") {
			t.Error("a repo whose lookup failed matched")
		}
	})
}
