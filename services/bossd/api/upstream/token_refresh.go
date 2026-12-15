package upstream

import (
	"context"
	"errors"
	"fmt"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// runTokenRefresher polls the TokenProvider on refreshInterval and calls
// Refresh whenever the cached token is within refreshThreshold of expiry.
// On successful refresh it emits a DaemonEvent_TokenRefresh on outbound
// so bosso re-verifies the JWT against WorkOS JWKS and updates its
// auth context for subsequent commands (decision #2).
//
// Returns an error when Refresh itself fails. Per the design, a transient
// refresh failure closes the stream — the outer Run loop reconnects, which
// forces a fresh register/handshake with whatever token is available. A
// terminal re-login failure (either BOS-659 state: an unconfirmed exchange
// outcome or an authoritative rejection) is different: it marks the shared
// AuthState first, so the loop pauses for `boss login` instead of reconnecting.
// When the TokenProvider is nil, the function blocks on ctx only (used
// by tests that don't exercise the refresh path).
func (c *StreamClient) runTokenRefresher(ctx context.Context, outbound chan<- *pb.DaemonEvent) error {
	if c.tokenProvider == nil {
		<-ctx.Done()
		return nil
	}
	// Carry the refresher's logger into Refresh so the provider's in-window
	// replay warning lands in the daemon log with the same component field as
	// the sign-out line it is meant to be read against (see logRefreshReplay).
	ctx = c.logger.WithContext(ctx)

	var retryBackoff time.Duration
	skipWait := false
	for {
		if !c.waitRefreshTick(ctx, skipWait) {
			return nil
		}
		skipWait = false

		expiresAt, remaining, due := c.checkRefreshDue()
		if !due {
			continue
		}

		c.logger.Debug().
			Dur("remaining", remaining).
			Msg("refreshing upstream token")

		newTok, err := c.tokenProvider.Refresh(ctx)
		if err != nil {
			var stop bool
			stop, skipWait, err = c.handleRefresherError(ctx, err, newTok, expiresAt, &retryBackoff)
			if stop {
				return err
			}
			continue
		}
		retryBackoff = 0
		if newTok == "" {
			// Refresh returned an empty token with no error. Treat as
			// a soft failure — try again on the next tick rather than
			// closing the stream for no reason.
			c.logger.Warn().Msg("token refresh returned empty token")
			continue
		}
		if stop, err := c.emitRefreshedToken(ctx, outbound, newTok); stop {
			return err
		}
	}
}

func (c *StreamClient) waitRefreshTick(ctx context.Context, skipWait bool) bool {
	if skipWait {
		return true
	}
	select {
	case <-ctx.Done():
		return false
	case <-c.clock.After(c.refreshInterval):
		return true
	}
}

func (c *StreamClient) checkRefreshDue() (time.Time, time.Duration, bool) {
	expiresAt := c.tokenProvider.ExpiresAt()
	if expiresAt.IsZero() {
		if reason := providerReloginReason(c.tokenProvider); reason != "" && c.noteZeroExpiry() {
			c.logger.Warn().
				Str("relogin_reason", reason).
				Msg("upstream token has no expiry and the stored credentials are marked for re-login; refresh is idle until `boss login`")
		}
		return time.Time{}, 0, false
	}
	remaining := expiresAt.Sub(c.clock.Now())
	if remaining > c.refreshThreshold {
		return expiresAt, remaining, false
	}
	return expiresAt, remaining, true
}

func (c *StreamClient) handleRefresherError(
	ctx context.Context,
	err error,
	newTok string,
	expiresAt time.Time,
	retryBackoff *time.Duration,
) (stop bool, skipWait bool, retErr error) {
	if errors.Is(err, ErrAuthExpired) {
		if c.authState != nil && c.authState.MarkNeedsLogin() {
			logReloginPause(&c.logger, "", err)
		}
		return true, false, fmt.Errorf("token refresh: %w", err)
	}
	if errors.Is(err, ErrRefreshOutcomeUnknown) && newTok == "" {
		wait, scheduled := refreshRetryDelay(c.tokenProvider)
		if scheduled {
			*retryBackoff = 0
		} else {
			*retryBackoff = nextRefreshRetryBackoff(*retryBackoff)
			wait = *retryBackoff
		}
		c.logUnknownOutcomeRetry(err, expiresAt.Sub(c.clock.Now()), wait)
		expired, cancelled := c.waitRefreshRetry(ctx, expiresAt, wait)
		if cancelled {
			return true, false, nil
		}
		if expired {
			return true, false, fmt.Errorf("token refresh: %w", err)
		}
		return false, true, nil
	}
	if remaining := expiresAt.Sub(c.clock.Now()); remaining > 0 && newTok == "" {
		event := c.logger.Warn().Err(err).Dur("remaining", remaining)
		if failure, ok := refreshFailureOf(err); ok {
			event = event.Str("refresh_failure_class", string(failure.class)).
				Bool("conn_reused", failure.connReused)
		}
		event.Msg("token refresh failed; retrying before expiry")
		return false, false, nil
	}
	return true, false, fmt.Errorf("token refresh: %w", err)
}

func (c *StreamClient) emitRefreshedToken(ctx context.Context, outbound chan<- *pb.DaemonEvent, newTok string) (bool, error) {
	// Guard against the zero-TTL refresh loop: a successful refresh that
	// still leaves the token at/under expiry means upstream handed back a
	// token we can't stay authenticated with (historically an expires_in:0
	// response). Surface it loudly — this previously spun silently every
	// refreshInterval and starved webhook delivery.
	if newExp := c.tokenProvider.ExpiresAt(); !newExp.IsZero() {
		if newRemaining := newExp.Sub(c.clock.Now()); newRemaining <= 0 {
			c.logger.Warn().
				Dur("remaining", newRemaining).
				Msg("upstream token still expired immediately after refresh; check token exp claim / expires_in")
		}
	}

	ev := &pb.DaemonEvent{
		Event: &pb.DaemonEvent_TokenRefresh{
			TokenRefresh: &pb.TokenRefresh{AccessToken: newTok},
		},
	}
	select {
	case outbound <- ev:
		return false, nil
	case <-ctx.Done():
		return true, nil
	case <-c.clock.After(5 * time.Second):
		// Outbound should never block this long — if it does, the
		// stream is almost certainly dead already. Return so the
		// outer loop notices.
		return true, fmt.Errorf("token refresh: outbound stalled")
	}
}

func (c *StreamClient) logUnknownOutcomeRetry(err error, remaining, retryIn time.Duration) {
	event := c.logger.Warn().Dur("remaining", remaining).Dur("retry_in", retryIn)
	if failure, ok := refreshFailureOf(err); ok {
		event = event.Str("refresh_failure_class", string(failure.class)).
			Bool("conn_reused", failure.connReused)
	}
	event.Msg("upstream token refresh outcome unconfirmed; retrying with backoff")
}

func (c *StreamClient) waitRefreshRetry(ctx context.Context, expiresAt time.Time, backoff time.Duration) (expired, cancelled bool) {
	remaining := expiresAt.Sub(c.clock.Now())
	if remaining <= 0 {
		return true, false
	}
	if backoff <= 0 {
		return false, ctx.Err() != nil
	}
	wait := backoff
	hitExpiry := false
	if remaining < wait {
		wait = remaining
		hitExpiry = true
	}
	select {
	case <-ctx.Done():
		return false, true
	case <-c.clock.After(wait):
		return hitExpiry || expiresAt.Sub(c.clock.Now()) <= 0, false
	}
}
