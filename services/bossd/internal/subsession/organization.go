package subsession

import (
	"context"
	"sync"
	"time"

	"github.com/recurser/bossalib/kit/safego"
	"github.com/rs/zerolog"
)

const (
	organizationScopeTTL     = 10 * time.Minute
	organizationScopeRetry   = time.Minute
	organizationScopeTimeout = 10 * time.Second
)

// OrganizationScopes answers SameOrganization from what is already known about
// each repo's organization. Placements are worked out on every read, so it
// never waits for a lookup: a repo that is unknown or stale is looked up in the
// background, one lookup per repo at a time.
type OrganizationScopes struct {
	// Lookup returns a key that two repos share exactly when one organization
	// owns both.
	Lookup func(ctx context.Context, repoID string) (string, error)
	// Changed, when set, is called after a lookup changes a repo's key.
	Changed func()
	Logger  zerolog.Logger

	mu    sync.Mutex
	cache map[string]organizationScope
}

type organizationScope struct {
	// key is the last successful answer, empty before the first.
	key        string
	due        time.Time
	refreshing bool
}

// SameOrganization reports whether both repos are known to share a scope. A
// repo never looked up successfully shares none.
func (o *OrganizationScopes) SameOrganization(_ context.Context, repoID, otherRepoID string) bool {
	a, b := o.known(repoID), o.known(otherRepoID)
	return a != "" && a == b
}

// known returns the repo's last answer and starts a refresh when it is due.
func (o *OrganizationScopes) known(repoID string) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	got := o.cache[repoID]
	if !got.refreshing && !time.Now().Before(got.due) {
		got.refreshing = true
		if o.cache == nil {
			o.cache = map[string]organizationScope{}
		}
		o.cache[repoID] = got
		safego.Go(o.Logger, func() { o.refresh(repoID) })
	}
	return got.key
}

// refresh looks the repo up. Only a successful lookup changes its key, so being
// offline or signed out keeps what was known.
func (o *OrganizationScopes) refresh(repoID string) {
	ctx, cancel := context.WithTimeout(context.Background(), organizationScopeTimeout)
	defer cancel()
	key, err := o.Lookup(ctx, repoID)

	o.mu.Lock()
	got := o.cache[repoID]
	got.refreshing, got.due = false, time.Now().Add(organizationScopeRetry)
	changed := err == nil && got.key != key
	if err == nil {
		got.key, got.due = key, time.Now().Add(organizationScopeTTL)
	}
	o.cache[repoID] = got
	o.mu.Unlock()

	if changed && o.Changed != nil {
		o.Changed()
	}
}
