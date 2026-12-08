// Package repoidentity verifies registered repositories using local provider credentials.
package repoidentity

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossd/internal/detach"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/ghusage"
)

const (
	identityTTL  = 10 * time.Minute
	fetchTimeout = 5 * time.Second
	// identityRefreshAhead is how long before expiry a lookup that finds a still
	// valid identity renews it in the background. Without it, the first lookup
	// after expiry waited on GitHub (0.5-0.9 s measured, up to fetchTimeout),
	// and the terminal writer asks on every output chunk, so every active
	// terminal on the machine stalled once per repository every ten minutes.
	// The renewal keeps a repository that is in use from ever expiring; one
	// left idle past its expiry still waits for a fresh read, as before.
	identityRefreshAhead = 2 * time.Minute
	// failureBackoffMin is how long a failed read stops further reads of its
	// origin. Each consecutive failure doubles it, up to identityTTL; a read
	// the provider refuses outright (404, 403) waits the full identityTTL at
	// once. Without it an unreadable repository was re-read on every lookup,
	// several times a second, and drained the shared API quota.
	failureBackoffMin = 30 * time.Second
)

// errBackingOff is a read skipped because origin's last read failed recently.
var errBackingOff = errors.New("repository identity read backing off after a failure")

// failure is the backoff after an origin's most recent failed read.
type failure struct {
	retryAt time.Time
	streak  int
}

// Reader is an optional provider capability, separate from vcs.Provider.
type Reader interface {
	GetRepositoryIdentity(context.Context, string) (int64, string, error)
}

type entry struct {
	visibility string
	repoID     int64
	expiresAt  time.Time
}

// Verifier caches successful reads from the local GitHub adapter.
// It does not accept provider identities from cloud payloads.
type Verifier struct {
	reader Reader
	now    func() time.Time
	mu     sync.Mutex
	cache  map[string]entry
	group  detach.Group
	logger zerolog.Logger
	// renewals holds the background renewal running for each origin, so a burst
	// of lookups inside the renewal window starts one renewal, not one each.
	renewals map[string]<-chan struct{}
	// failures holds the backoff for each origin whose last read failed.
	failures map[string]failure
}

// New constructs a verifier for a locally credentialed provider.
func New(reader Reader, logger zerolog.Logger) *Verifier {
	return &Verifier{
		reader:   reader,
		logger:   logger,
		now:      time.Now,
		cache:    make(map[string]entry),
		renewals: make(map[string]<-chan struct{}),
		failures: make(map[string]failure),
	}
}

func localIdentity(repo domain.Repo) (config.RepoIdentity, string) {
	id := config.RepoIdentity{LocalPath: repo.LocalPath, Visibility: "unknown"}
	origin := vcs.CanonicalRepoURL(repo.OriginURL)
	parsed, err := url.Parse(origin)
	if err != nil || origin == "" {
		return id, ""
	}
	id.Host = parsed.Host
	id.Name = strings.TrimPrefix(parsed.Path, "/")
	return id, origin
}

// LastVerifiedIdentity returns local metadata and the last successful provider ID.
// It is only for matching local policy changes on idle terminals. Active content
// and control require Identity, which refreshes expired verification.
// This method never starts or waits for a provider lookup.
func (v *Verifier) LastVerifiedIdentity(repo domain.Repo) config.RepoIdentity {
	id, origin := localIdentity(repo)
	v.mu.Lock()
	defer v.mu.Unlock()
	cached := v.cache[origin]
	if cached.repoID > 0 {
		id.ProviderRepoID = cached.repoID
		id.IsIDVerified = true
	}
	return id
}

// Identity combines the registered repo row with a freshly verified GitHub identity.
// An expired identity is never returned while its replacement is being fetched.
// A valid one is returned at once; inside its last identityRefreshAhead it is
// also renewed in the background, so a repository in use never expires.
// After a failed read, the local identity is returned without a provider read
// until the origin's backoff elapses.
func (v *Verifier) Identity(ctx context.Context, repo domain.Repo) config.RepoIdentity {
	id, origin := localIdentity(repo)
	if id.Host != "github.com" || v.reader == nil || ctx.Err() != nil {
		return id
	}
	if cached, ok := v.valid(origin); ok {
		if !v.now().Before(cached.expiresAt.Add(-identityRefreshAhead)) {
			v.renew(origin)
		}
		return withVerified(id, cached)
	}
	if v.backingOff(origin) {
		return id
	}
	verified, err := detach.Flight(ctx, &v.group, v.logger, origin, fetchTimeout, v.fetcher(origin))
	if err != nil || ctx.Err() != nil {
		return id
	}
	if verified.repoID > 0 && v.now().Before(verified.expiresAt) {
		return withVerified(id, verified)
	}
	return id
}

func withVerified(id config.RepoIdentity, verified entry) config.RepoIdentity {
	id.ProviderRepoID = verified.repoID
	id.IsIDVerified = true
	id.Visibility = verified.visibility
	return id
}

// valid returns the cached identity for origin when it has not expired.
func (v *Verifier) valid(origin string) (entry, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	cached, ok := v.cache[origin]
	return cached, ok && cached.repoID > 0 && v.now().Before(cached.expiresAt)
}

// backingOff reports whether origin's last read failed and its backoff has
// not elapsed.
func (v *Verifier) backingOff(origin string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.backingOffLocked(origin)
}

func (v *Verifier) backingOffLocked(origin string) bool {
	last, ok := v.failures[origin]
	return ok && v.now().Before(last.retryAt)
}

// recordFailure starts or extends origin's backoff after a failed read.
func (v *Verifier) recordFailure(origin string, err error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now()
	last := v.failures[origin]
	last.streak++
	last.retryAt = now.Add(failureBackoff(err, last.streak, now))
	v.failures[origin] = last
	v.logger.Debug().Err(err).Str("origin", origin).Time("retryAt", last.retryAt).Msg("repository identity read failed; backing off")
}

// failureBackoff is how long to wait after the streak-th consecutive failed
// read. A refusal waits identityTTL; an exhausted quota waits for its reset;
// anything else doubles from failureBackoffMin. None waits past identityTTL.
func failureBackoff(err error, streak int, now time.Time) time.Duration {
	if refused(err) {
		return identityTTL
	}
	delay := failureBackoffMin
	for i := 1; i < streak && delay < identityTTL; i++ {
		delay *= 2
	}
	if reset, ok := vcs.RateLimitResetAt(err); ok && vcs.IsRateLimited(err) {
		delay = max(delay, reset.Sub(now))
	}
	return min(delay, identityTTL)
}

// refused reports whether the provider answered that the local credentials
// cannot read the repository, which retrying soon will not change.
func refused(err error) bool {
	if vcs.IsRateLimited(err) {
		return false
	}
	text := err.Error()
	return strings.Contains(text, "HTTP 404") || strings.Contains(text, "HTTP 403") || strings.Contains(text, "Not Found")
}

// renew starts one background renewal of origin's identity unless one is
// already running or origin is backing off after a failed read. A failed
// renewal leaves the cached identity to expire.
func (v *Verifier) renew(origin string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.backingOffLocked(origin) {
		return
	}
	if running, ok := v.renewals[origin]; ok {
		select {
		case <-running:
		default:
			return
		}
	}
	v.renewals[origin] = safego.Go(v.logger, func() {
		if _, err := detach.Flight(context.Background(), &v.group, v.logger, origin, fetchTimeout, v.fetcher(origin)); err != nil {
			v.logger.Debug().Err(err).Str("origin", origin).Msg("repository identity renewal failed")
		}
	})
}

// fetcher reads origin's identity from the provider unless the cache already
// holds one outside its renewal window, the answer a flight joined late gets,
// or origin is backing off after a failed read, which a flight started just
// before that failure was recorded would otherwise repeat.
func (v *Verifier) fetcher(origin string) func(context.Context) (entry, error) {
	return func(fetchCtx context.Context) (entry, error) {
		v.mu.Lock()
		cached, ok := v.cache[origin]
		if ok && v.now().Before(cached.expiresAt.Add(-identityRefreshAhead)) {
			v.mu.Unlock()
			return cached, nil
		}
		if v.backingOffLocked(origin) {
			v.mu.Unlock()
			return entry{}, errBackingOff
		}
		v.mu.Unlock()
		started := v.now()
		repoID, visibility, readErr := v.reader.GetRepositoryIdentity(ghusage.WithLabel(fetchCtx, ghusage.LabelRepoIdentity), origin)
		if readErr == nil {
			readErr = fetchCtx.Err()
		}
		if readErr != nil {
			v.recordFailure(origin, readErr)
			return entry{}, readErr
		}
		fresh := entry{repoID: repoID, visibility: normalizeVisibility(visibility), expiresAt: started.Add(identityTTL)}
		if repoID <= 0 || !v.now().Before(fresh.expiresAt) {
			return entry{}, nil
		}
		v.mu.Lock()
		v.cache[origin] = fresh
		delete(v.failures, origin)
		v.mu.Unlock()
		return fresh, nil
	}
}

func normalizeVisibility(raw string) string {
	switch raw {
	case "public", "internal":
		return "public"
	case "private":
		return "private"
	default:
		return "unknown"
	}
}
