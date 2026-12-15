package upstream

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rs/zerolog"
)

const (
	refreshRetryInitialBackoff = 30 * time.Second
	refreshRetryMaxBackoff     = 10 * time.Minute
)

func nextRefreshRetryBackoff(current time.Duration) time.Duration {
	if current <= 0 {
		return refreshRetryInitialBackoff
	}
	next := current * 2
	if next > refreshRetryMaxBackoff {
		return refreshRetryMaxBackoff
	}
	return next
}

type refreshSnapshot struct {
	access                        string
	refresh                       string
	pendingReason                 string
	scopeRefused                  bool
	retrying                      bool
	nextRetryAt                   time.Time
	lastUnconfirmedTok            string
	startupUnknownRecoveryPending bool
}

func (s refreshSnapshot) isStartupRecovery() bool {
	return s.pendingReason == reloginReasonRefreshOutcomeUnknown &&
		s.refresh != "" &&
		s.startupUnknownRecoveryPending
}

func (s refreshSnapshot) allowsPersistedUnknown(latest *keychainTokens) bool {
	if latest == nil || latest.reloginReason() != reloginReasonRefreshOutcomeUnknown || latest.RefreshToken == "" {
		return false
	}
	return s.isStartupRecovery() || (s.retrying && latest.RefreshToken == s.refresh)
}

func (p *KeychainTokenProvider) now() time.Time {
	if p.clock != nil {
		return p.clock()
	}
	return time.Now()
}

func (p *KeychainTokenProvider) snapshotForRefresh() refreshSnapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return refreshSnapshot{
		access:                        p.accessToken,
		refresh:                       p.refreshToken,
		pendingReason:                 p.reloginReason,
		scopeRefused:                  p.isScopeRefusedLocked(),
		retrying:                      p.retryingRefresh,
		nextRetryAt:                   p.nextRetryAt,
		lastUnconfirmedTok:            p.lastUnconfirmedTok,
		startupUnknownRecoveryPending: p.startupUnknownRecoveryPending,
	}
}

// IsRetryingRefresh reports whether the provider has entered backoff retry mode
// after an unconfirmed refresh outcome, rather than signing out.
func (p *KeychainTokenProvider) IsRetryingRefresh() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.retryingRefresh
}

// RefreshRetryAfter reports how long remains until the next allowed refresh
// attempt while the provider is in retry backoff. ok is true whenever the
// provider is retrying, even if the deadline has elapsed (returning 0).
func (p *KeychainTokenProvider) RefreshRetryAfter() (time.Duration, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if !p.retryingRefresh {
		return 0, false
	}
	remaining := p.nextRetryAt.Sub(p.now())
	if remaining < 0 {
		return 0, true
	}
	return remaining, true
}

// NeedsStartupRefresh reports whether the provider loaded a persisted
// refresh_outcome_unknown record with a refresh token that should get one
// startup recovery probe before waiting for `boss login`.
func (p *KeychainTokenProvider) NeedsStartupRefresh() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.startupUnknownRecoveryPending && p.refreshToken != "" && !p.isScopeRefusedLocked()
}

func (p *KeychainTokenProvider) resetRetryStateLocked() {
	p.retryingRefresh = false
	p.retryBackoff = 0
	p.nextRetryAt = time.Time{}
	p.lastUnconfirmedTok = ""
}

func (p *KeychainTokenProvider) retryBackoffError(snap refreshSnapshot) error {
	if !snap.retrying {
		return nil
	}
	now := p.now()
	if !now.Before(snap.nextRetryAt) {
		return nil
	}
	return fmt.Errorf("%w: retry backoff (%s remaining)", ErrRefreshOutcomeUnknown, snap.nextRetryAt.Sub(now).Round(time.Second))
}

func (p *KeychainTokenProvider) enterRefreshRetryBackoff(refreshTok string, cause error) (string, error) {
	current, loadErr := loadKeychainTokensFn()
	if keychainRecordDeleted(loadErr) {
		p.clearCache()
		return "", errCredentialsRemoved
	}
	if loadErr == nil {
		if current.reloginReason() == "" && current.RefreshToken != "" && current.RefreshToken != refreshTok {
			p.mu.Lock()
			p.applyTokensLocked(current)
			p.mu.Unlock()
			if current.valid() {
				return p.scopedAccessToken(current.AccessToken), nil
			}
			return "", errRefreshSuperseded
		}
		if reason := current.reloginReason(); reason != "" &&
			(reason != reloginReasonRefreshOutcomeUnknown || current.RefreshToken == "") {
			p.mu.Lock()
			p.applyTokensLocked(current)
			p.mu.Unlock()
			return "", reloginError(reason)
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.retryingRefresh && p.refreshToken == refreshTok {
		p.retryBackoff = nextRefreshRetryBackoff(p.retryBackoff)
	} else {
		p.retryBackoff = refreshRetryInitialBackoff
	}
	p.retryingRefresh = true
	p.nextRetryAt = p.now().Add(p.retryBackoff)
	p.refreshToken = refreshTok
	p.reloginReason = ""
	p.startupUnknownRecoveryPending = false
	if errors.Is(cause, ErrRefreshOutcomeUnknown) {
		p.lastUnconfirmedTok = refreshTok
	}
	return "", cause
}

type refreshRetrier interface {
	IsRetryingRefresh() bool
}

type refreshRetryScheduler interface {
	RefreshRetryAfter() (time.Duration, bool)
}

type startupRefreshNeeder interface {
	NeedsStartupRefresh() bool
}

func isRetryingRefresh(tp TokenProvider) bool {
	r, ok := tp.(refreshRetrier)
	return ok && r != nil && r.IsRetryingRefresh()
}

func refreshRetryDelay(tp TokenProvider) (time.Duration, bool) {
	s, ok := tp.(refreshRetryScheduler)
	if !ok || s == nil {
		return 0, false
	}
	return s.RefreshRetryAfter()
}

func needsStartupRefresh(tp TokenProvider) bool {
	n, ok := tp.(startupRefreshNeeder)
	return ok && n != nil && n.NeedsStartupRefresh()
}

func providerNow(tokens TokenProvider, fallback Clock) time.Time {
	if p, ok := tokens.(*KeychainTokenProvider); ok && p != nil && p.clock != nil {
		return p.clock()
	}
	if fallback != nil {
		return fallback.Now()
	}
	return time.Now()
}

func isExpiredToken(tokens TokenProvider, now time.Time) bool {
	if tokens == nil {
		return false
	}
	exp := tokens.ExpiresAt()
	return !exp.IsZero() && !exp.After(now)
}

func reloadTokensIfSupported(tokens TokenProvider) {
	if r, ok := tokens.(reloader); ok {
		r.Reload()
	}
}

func streamTokenNeedsRefresh(tokens TokenProvider, exp time.Time) bool {
	if !exp.IsZero() {
		return exp.Sub(providerNow(tokens, nil)) < 60*time.Second
	}
	return isRetryingRefresh(tokens) || needsStartupRefresh(tokens)
}

func handleStreamRefreshError(
	err error,
	tokens TokenProvider,
	authState *AuthState,
	logger *zerolog.Logger,
	prefix string,
	reloadOnMiss bool,
) bool {
	if errors.Is(err, ErrAuthExpired) && authState != nil {
		if authState.MarkNeedsLogin() {
			logReloginPause(logger, prefix, err)
		}
		return false
	}
	retrying := errors.Is(err, ErrRefreshOutcomeUnknown) || isRetryingRefresh(tokens)
	if reloadOnMiss {
		if !retrying {
			logger.Warn().Err(err).Msg("token refresh failed; reloading keychain")
		}
		reloadTokensIfSupported(tokens)
	}
	return retrying
}

func markStreamPausedWithoutToken(
	tokens TokenProvider,
	jwt string,
	authState *AuthState,
	logger *zerolog.Logger,
	prefix string,
	refreshRetrying bool,
) {
	if jwt != "" || authState == nil || refreshRetrying {
		return
	}
	if isRetryingRefresh(tokens) || needsStartupRefresh(tokens) {
		return
	}
	if authState.MarkNeedsLogin() {
		logger.Warn().Msg(prefix + noCredentialsPauseMessage(tokens))
	}
}

func resolveStreamBearerToken(
	ctx context.Context,
	tokens TokenProvider,
	fallbackJWT string,
	authState *AuthState,
	logger *zerolog.Logger,
	prefix string,
	reloadOnMiss bool,
) string {
	if tokens == nil {
		markStreamPausedWithoutToken(nil, fallbackJWT, authState, logger, prefix, false)
		return fallbackJWT
	}
	exp := tokens.ExpiresAt()
	if exp.IsZero() && reloadOnMiss {
		reloadTokensIfSupported(tokens)
		exp = tokens.ExpiresAt()
	}
	refreshRetrying := false
	if streamTokenNeedsRefresh(tokens, exp) {
		if _, err := tokens.Refresh(logger.WithContext(ctx)); err != nil {
			refreshRetrying = handleStreamRefreshError(err, tokens, authState, logger, prefix, reloadOnMiss)
		}
	}
	jwt := fallbackJWT
	retrying := refreshRetrying || isRetryingRefresh(tokens)
	switch t := tokens.Token(); {
	case retrying && (t == "" || isExpiredToken(tokens, providerNow(tokens, nil))):
		jwt = ""
	case t != "":
		jwt = t
	}
	markStreamPausedWithoutToken(tokens, jwt, authState, logger, prefix, refreshRetrying)
	return jwt
}

func authWaitChannel(authState *AuthState) <-chan struct{} {
	if authState == nil {
		return nil
	}
	return authState.Wait()
}

func sleepRefreshRetry(
	ctx context.Context,
	authState *AuthState,
	authWait <-chan struct{},
	clock Clock,
	wakeCh <-chan struct{},
	wait time.Duration,
) {
	select {
	case <-ctx.Done():
	case <-authState.NeedsLoginSignal():
	case <-authWait:
	case <-wakeCh:
	case <-clock.After(wait):
	}
}

func waitForRefreshRetryBackoff(
	ctx context.Context,
	tokens TokenProvider,
	authState *AuthState,
	clock Clock,
	wakeCh <-chan struct{},
	logger *zerolog.Logger,
	prefix string,
	fallbackWait time.Duration,
) bool {
	if tokens == nil {
		return false
	}
	authWait := authWaitChannel(authState)
	wait, retrying := refreshRetryDelay(tokens)
	if !retrying {
		return false
	}
	if tok := tokens.Token(); tok != "" && !isExpiredToken(tokens, providerNow(tokens, clock)) {
		return false
	}
	if wait > 0 {
		logger.Debug().Dur("retry_in", wait).Msg(prefix + "waiting for token refresh retry backoff before dialing")
		sleepRefreshRetry(ctx, authState, authWait, clock, wakeCh, wait)
		return true
	}
	if _, err := tokens.Refresh(logger.WithContext(ctx)); err != nil {
		if errors.Is(err, ErrAuthExpired) && authState != nil {
			if authState.MarkNeedsLogin() {
				logReloginPause(logger, prefix, err)
			}
			return true
		}
		if nextWait, still := refreshRetryDelay(tokens); still && nextWait <= 0 {
			sleepRefreshRetry(ctx, authState, authWait, clock, wakeCh, fallbackWait)
		}
	}
	return true
}
