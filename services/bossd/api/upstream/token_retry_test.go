package upstream

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/adapter/tmux"
	"github.com/rs/zerolog"
)

func TestKeychainTokenProviderRefreshRecoversAfterTimeouts_OnboardingAuth_AC303801(t *testing.T) {
	t.Setenv("BOSS_TEST_WORKOS_CLIENT_ID", "client")
	synctest.Test(t, func(t *testing.T) {
		var lockMu sync.Mutex
		withTokenRefreshHooks(t, &lockMu)

		ring := &fakeKeychain{record: &keychainTokens{
			AccessToken:  "old-access",
			RefreshToken: "old-refresh",
			ExpiresAt:    time.Now().Add(-time.Minute),
			Email:        "dave@example.com",
		}}
		ring.install(t)

		const failCalls = maxAmbiguousDispatches + 2
		var calls int
		refreshWorkOSTokenFn = func(_ context.Context, _, refreshTok string) (*keychainTokens, error) {
			calls++
			if refreshTok != "old-refresh" {
				t.Fatalf("call %d refreshTok = %q, want old-refresh", calls, refreshTok)
			}
			if calls <= failCalls {
				return nil, fmt.Errorf("%w: %w", ErrRefreshOutcomeUnknown, context.DeadlineExceeded)
			}
			return &keychainTokens{
				AccessToken:  "recovered-access",
				RefreshToken: "recovered-refresh",
				ExpiresAt:    time.Now().Add(time.Hour),
			}, nil
		}

		p := testProvider(ring.snapshot())

		if _, err := p.Refresh(context.Background()); !errors.Is(err, ErrRefreshOutcomeUnknown) || errors.Is(err, ErrAuthExpired) {
			t.Fatalf("first Refresh error = %v, want non-terminal ErrRefreshOutcomeUnknown", err)
		}
		if calls != maxAmbiguousDispatches || !p.IsRetryingRefresh() {
			t.Fatalf("after initial burst: calls=%d retrying=%v", calls, p.IsRetryingRefresh())
		}

		p.Reload()
		if !p.IsRetryingRefresh() {
			t.Fatal("Reload on unchanged record cleared IsRetryingRefresh")
		}

		time.Sleep(30 * time.Second)
		if _, err := p.Refresh(context.Background()); !errors.Is(err, ErrRefreshOutcomeUnknown) || errors.Is(err, ErrAuthExpired) {
			t.Fatalf("probe 1 error = %v, want non-terminal ErrRefreshOutcomeUnknown", err)
		}
		if calls != maxAmbiguousDispatches+1 {
			t.Fatalf("calls after probe 1 = %d, want %d", calls, maxAmbiguousDispatches+1)
		}

		time.Sleep(1 * time.Minute)
		if _, err := p.Refresh(context.Background()); !errors.Is(err, ErrRefreshOutcomeUnknown) || errors.Is(err, ErrAuthExpired) {
			t.Fatalf("probe 2 error = %v, want non-terminal ErrRefreshOutcomeUnknown", err)
		}
		if calls != failCalls {
			t.Fatalf("calls after probe 2 = %d, want %d", calls, failCalls)
		}

		time.Sleep(2 * time.Minute)
		tok, err := p.Refresh(context.Background())
		if err != nil {
			t.Fatalf("recovery Refresh error = %v, want nil", err)
		}
		if tok != "recovered-access" || p.Token() != "recovered-access" {
			t.Fatalf("recovered token = (%q, %q), want recovered-access", tok, p.Token())
		}
		if p.IsRetryingRefresh() {
			t.Fatal("IsRetryingRefresh should be false after recovery")
		}
		if reason := p.ReloginReason(); reason != "" {
			t.Fatalf("ReloginReason = %q, want empty", reason)
		}
		saved := ring.snapshot()
		if saved.NeedsRelogin || saved.ReloginReason != "" {
			t.Fatalf("saved marker = (%v, %q), want clean record", saved.NeedsRelogin, saved.ReloginReason)
		}
		if saved.AccessToken != "recovered-access" || saved.RefreshToken != "recovered-refresh" || saved.Email != "dave@example.com" {
			t.Fatalf("saved record = %+v, want recovered tokens with retained email", saved)
		}
	})
}

func TestKeychainTokenProviderRefreshBackoffStopsOnAuthoritativeRejection_OnboardingAuth_AC303801(t *testing.T) {
	for _, tc := range []struct {
		name       string
		rejectErr  error
		wantReason string
	}{
		{
			name:       "already exchanged keeps refresh_outcome_unknown",
			rejectErr:  ErrRefreshTokenAlreadyExchanged,
			wantReason: reloginReasonRefreshOutcomeUnknown,
		},
		{
			name:       "plain invalid_grant records refresh_token_rejected",
			rejectErr:  ErrRefreshTokenRejected,
			wantReason: reloginReasonRefreshTokenRejected,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("BOSS_TEST_WORKOS_CLIENT_ID", "client")
			synctest.Test(t, func(t *testing.T) {
				var lockMu sync.Mutex
				withTokenRefreshHooks(t, &lockMu)

				ring := &fakeKeychain{record: &keychainTokens{
					AccessToken:  "old-access",
					RefreshToken: "old-refresh",
					ExpiresAt:    time.Now().Add(-time.Minute),
					Email:        "dave@example.com",
				}}
				ring.install(t)

				var calls int
				refreshWorkOSTokenFn = func(context.Context, string, string) (*keychainTokens, error) {
					calls++
					if calls <= maxAmbiguousDispatches {
						return nil, fmt.Errorf("%w: timeout", ErrRefreshOutcomeUnknown)
					}
					return nil, fmt.Errorf("refresh failed (HTTP 400): %w", tc.rejectErr)
				}

				p := testProvider(ring.snapshot())
				if _, err := p.Refresh(context.Background()); !errors.Is(err, ErrRefreshOutcomeUnknown) || errors.Is(err, ErrAuthExpired) {
					t.Fatalf("initial Refresh error = %v, want retryable unknown", err)
				}

				time.Sleep(refreshRetryInitialBackoff)
				_, err := p.Refresh(context.Background())
				if !errors.Is(err, ErrAuthExpired) || !errors.Is(err, tc.rejectErr) {
					t.Fatalf("rejection Refresh error = %v, want ErrAuthExpired + %v", err, tc.rejectErr)
				}
				if p.IsRetryingRefresh() {
					t.Fatal("IsRetryingRefresh must be false after authoritative rejection")
				}
				if p.ReloginReason() != tc.wantReason {
					t.Fatalf("provider ReloginReason = %q, want %q", p.ReloginReason(), tc.wantReason)
				}
				saved := ring.snapshot()
				if !saved.NeedsRelogin || saved.ReloginReason != tc.wantReason {
					t.Fatalf("saved marker = (%v, %q), want (true, %q)", saved.NeedsRelogin, saved.ReloginReason, tc.wantReason)
				}
				if saved.AccessToken != "" || saved.RefreshToken != "" || saved.Email != "dave@example.com" {
					t.Fatalf("saved record = %+v, want wiped tokens with retained email", saved)
				}

				before := calls
				time.Sleep(refreshRetryMaxBackoff)
				if _, err := p.Refresh(context.Background()); !errors.Is(err, ErrAuthExpired) {
					t.Fatalf("post-rejection Refresh error = %v, want ErrAuthExpired", err)
				}
				if calls != before {
					t.Fatalf("calls after rejection = %d, want %d (must stop retrying)", calls, before)
				}
			})
		})
	}
}

func TestKeychainTokenProviderStartupUnknownOutcomeRecovery_OnboardingAuth_AC303801(t *testing.T) {
	t.Run("working WorkOS signs back in and clears marker", func(t *testing.T) {
		t.Setenv("BOSS_TEST_WORKOS_CLIENT_ID", "client")
		var lockMu sync.Mutex
		withTokenRefreshHooks(t, &lockMu)

		ring := &fakeKeychain{record: &keychainTokens{
			AccessToken:   "stale-access",
			RefreshToken:  "persisted-refresh",
			ExpiresAt:     time.Now().Add(-time.Hour),
			Email:         "dave@example.com",
			NeedsRelogin:  true,
			ReloginReason: reloginReasonRefreshOutcomeUnknown,
		}}
		ring.install(t)

		var calls int
		refreshWorkOSTokenFn = func(_ context.Context, _, refreshTok string) (*keychainTokens, error) {
			calls++
			if refreshTok != "persisted-refresh" {
				t.Fatalf("refreshTok = %q, want persisted-refresh", refreshTok)
			}
			return &keychainTokens{
				AccessToken:  "fresh-access",
				RefreshToken: "fresh-refresh",
				ExpiresAt:    time.Now().Add(time.Hour),
			}, nil
		}

		p := &KeychainTokenProvider{clientIDEnv: "BOSS_TEST_WORKOS_CLIENT_ID"}
		p.Reload()
		if !p.NeedsStartupRefresh() {
			t.Fatal("NeedsStartupRefresh() = false, want true for persisted refresh_outcome_unknown with refresh token")
		}
		if p.Token() != "" {
			t.Fatalf("Token() before startup probe = %q, want empty", p.Token())
		}

		tok, err := p.Refresh(context.Background())
		if err != nil {
			t.Fatalf("startup Refresh error = %v, want nil", err)
		}
		if tok != "fresh-access" || p.Token() != "fresh-access" {
			t.Fatalf("recovered token = (%q, %q), want fresh-access", tok, p.Token())
		}
		if calls != 1 {
			t.Fatalf("WorkOS calls = %d, want 1", calls)
		}
		if p.NeedsStartupRefresh() || p.IsRetryingRefresh() || p.ReloginReason() != "" {
			t.Fatalf("provider state after startup recovery = (startup=%v, retrying=%v, reason=%q)",
				p.NeedsStartupRefresh(), p.IsRetryingRefresh(), p.ReloginReason())
		}
		saved := ring.snapshot()
		if saved.NeedsRelogin || saved.ReloginReason != "" || saved.AccessToken != "fresh-access" || saved.RefreshToken != "fresh-refresh" {
			t.Fatalf("saved record = %+v, want clean recovered record", saved)
		}
	})

	for _, rejectErr := range []error{ErrRefreshTokenRejected, ErrRefreshTokenAlreadyExchanged} {
		t.Run("rejection keeps refresh_outcome_unknown: "+rejectErr.Error(), func(t *testing.T) {
			t.Setenv("BOSS_TEST_WORKOS_CLIENT_ID", "client")
			var lockMu sync.Mutex
			withTokenRefreshHooks(t, &lockMu)

			ring := &fakeKeychain{record: &keychainTokens{
				RefreshToken:  "persisted-refresh",
				Email:         "dave@example.com",
				NeedsRelogin:  true,
				ReloginReason: reloginReasonRefreshOutcomeUnknown,
			}}
			ring.install(t)

			var calls int
			refreshWorkOSTokenFn = func(context.Context, string, string) (*keychainTokens, error) {
				calls++
				return nil, fmt.Errorf("refresh failed (HTTP 400): %w", rejectErr)
			}

			p := &KeychainTokenProvider{clientIDEnv: "BOSS_TEST_WORKOS_CLIENT_ID"}
			p.Reload()
			if !p.NeedsStartupRefresh() {
				t.Fatal("NeedsStartupRefresh() = false, want true")
			}

			_, err := p.Refresh(context.Background())
			if !errors.Is(err, ErrAuthExpired) {
				t.Fatalf("startup rejection error = %v, want ErrAuthExpired", err)
			}
			if calls != 1 {
				t.Fatalf("WorkOS calls = %d, want 1", calls)
			}
			if p.NeedsStartupRefresh() || p.IsRetryingRefresh() {
				t.Fatalf("provider must stop retrying after rejection: startup=%v retrying=%v", p.NeedsStartupRefresh(), p.IsRetryingRefresh())
			}
			saved := ring.snapshot()
			if !saved.NeedsRelogin || saved.ReloginReason != reloginReasonRefreshOutcomeUnknown {
				t.Fatalf("saved marker = (%v, %q), want (true, %q)", saved.NeedsRelogin, saved.ReloginReason, reloginReasonRefreshOutcomeUnknown)
			}
			if saved.RefreshToken != "" || saved.AccessToken != "" || saved.Email != "dave@example.com" {
				t.Fatalf("saved record = %+v, want wiped tokens with retained email", saved)
			}
		})
	}

	t.Run("timeout on startup enters backoff and recovers later", func(t *testing.T) {
		t.Setenv("BOSS_TEST_WORKOS_CLIENT_ID", "client")
		synctest.Test(t, func(t *testing.T) {
			var lockMu sync.Mutex
			withTokenRefreshHooks(t, &lockMu)

			ring := &fakeKeychain{record: &keychainTokens{
				RefreshToken:  "persisted-refresh",
				Email:         "dave@example.com",
				NeedsRelogin:  true,
				ReloginReason: reloginReasonRefreshOutcomeUnknown,
			}}
			ring.install(t)

			var calls int
			refreshWorkOSTokenFn = func(context.Context, string, string) (*keychainTokens, error) {
				calls++
				if calls == 1 {
					return nil, fmt.Errorf("%w: timeout", ErrRefreshOutcomeUnknown)
				}
				return &keychainTokens{
					AccessToken:  "recovered-after-startup-stall",
					RefreshToken: "new-refresh",
					ExpiresAt:    time.Now().Add(time.Hour),
				}, nil
			}

			p := &KeychainTokenProvider{clientIDEnv: "BOSS_TEST_WORKOS_CLIENT_ID"}
			p.Reload()

			_, err := p.Refresh(context.Background())
			if !errors.Is(err, ErrRefreshOutcomeUnknown) || errors.Is(err, ErrAuthExpired) {
				t.Fatalf("startup timeout error = %v, want non-terminal ErrRefreshOutcomeUnknown", err)
			}
			if calls != 1 {
				t.Fatalf("startup probe calls = %d, want 1", calls)
			}
			if !p.IsRetryingRefresh() || p.NeedsStartupRefresh() || p.ReloginReason() != "" {
				t.Fatalf("state after startup timeout = (retrying=%v, startup=%v, reason=%q)",
					p.IsRetryingRefresh(), p.NeedsStartupRefresh(), p.ReloginReason())
			}

			p.Reload()
			if !p.IsRetryingRefresh() || p.NeedsStartupRefresh() {
				t.Fatalf("Reload clobbered startup retry state: retrying=%v startup=%v",
					p.IsRetryingRefresh(), p.NeedsStartupRefresh())
			}

			time.Sleep(refreshRetryInitialBackoff)
			tok, err := p.Refresh(context.Background())
			if err != nil || tok != "recovered-after-startup-stall" {
				t.Fatalf("post-backoff Refresh = (%q, %v), want recovered token", tok, err)
			}
			if saved := ring.snapshot(); saved.NeedsRelogin || saved.ReloginReason != "" {
				t.Fatalf("saved record = %+v, want clean record after recovery", saved)
			}
		})
	})
}

func TestKeychainTokenProviderRetryBackoffScheduleWithSynctest_OnboardingAuth_AC303801(t *testing.T) {
	t.Setenv("BOSS_TEST_WORKOS_CLIENT_ID", "client")
	synctest.Test(t, func(t *testing.T) {
		var lockMu sync.Mutex
		withTokenRefreshHooks(t, &lockMu)

		ring := &fakeKeychain{record: &keychainTokens{
			AccessToken:  "old-access",
			RefreshToken: "old-refresh",
			ExpiresAt:    time.Now().Add(-time.Minute),
		}}
		ring.install(t)

		var calls int
		refreshWorkOSTokenFn = func(context.Context, string, string) (*keychainTokens, error) {
			calls++
			return nil, fmt.Errorf("%w: dial timeout", ErrRefreshOutcomeUnknown)
		}

		p := testProvider(ring.snapshot())
		if _, err := p.Refresh(context.Background()); !errors.Is(err, ErrRefreshOutcomeUnknown) {
			t.Fatalf("initial Refresh error = %v, want ErrRefreshOutcomeUnknown", err)
		}
		if calls != maxAmbiguousDispatches {
			t.Fatalf("initial calls = %d, want %d", calls, maxAmbiguousDispatches)
		}

		wantSchedule := []time.Duration{
			30 * time.Second,
			1 * time.Minute,
			2 * time.Minute,
			4 * time.Minute,
			8 * time.Minute,
			10 * time.Minute,
			10 * time.Minute,
		}
		for i, wait := range wantSchedule {
			before := calls
			time.Sleep(wait - time.Second)
			if _, err := p.Refresh(context.Background()); !errors.Is(err, ErrRefreshOutcomeUnknown) || errors.Is(err, ErrAuthExpired) {
				t.Fatalf("step %d pre-deadline error = %v, want retryable ErrRefreshOutcomeUnknown", i, err)
			}
			if calls != before {
				t.Fatalf("step %d called WorkOS %d time(s) before %v backoff elapsed", i, calls-before, wait)
			}

			time.Sleep(time.Second)
			if _, err := p.Refresh(context.Background()); !errors.Is(err, ErrRefreshOutcomeUnknown) || errors.Is(err, ErrAuthExpired) {
				t.Fatalf("step %d at-deadline error = %v, want retryable ErrRefreshOutcomeUnknown", i, err)
			}
			if calls != before+1 {
				t.Fatalf("step %d calls = %d, want %d (1 probe dispatch)", i, calls, before+1)
			}
		}
	})
}

func TestTokenRefresherUnknownOutcomeBackoffWithSynctest_OnboardingAuth_AC303801(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var callTimes []time.Time
		start := time.Now()
		tp := &fakeTokenProvider{
			token:     "old",
			expiresAt: start.Add(2 * time.Hour),
		}
		tp.refreshFn = func(_ context.Context) (string, error) {
			mu.Lock()
			callTimes = append(callTimes, time.Now())
			n := len(callTimes)
			mu.Unlock()
			if n <= 7 {
				return "", fmt.Errorf("%w: timeout", ErrRefreshOutcomeUnknown)
			}
			tp.mu.Lock()
			tp.token = "fresh-after-backoff"
			tp.expiresAt = time.Now().Add(2 * time.Hour)
			tp.mu.Unlock()
			return "fresh-after-backoff", nil
		}

		authState := NewAuthState()
		client := NewStreamClient(StreamClientConfig{
			CloudControl:     fixedCloudControl("full"),
			TokenProvider:    tp,
			AuthState:        authState,
			Logger:           zerolog.Nop(),
			RefreshInterval:  15 * time.Second,
			RefreshThreshold: 3 * time.Hour,
		})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		outbound := make(chan *pb.DaemonEvent, 4)
		errCh := make(chan error, 1)
		go func() {
			errCh <- client.runTokenRefresher(ctx, outbound)
		}()

		ev := <-outbound
		if tr := ev.GetTokenRefresh(); tr == nil || tr.GetAccessToken() != "fresh-after-backoff" {
			t.Fatalf("emitted event = %v, want TokenRefresh{fresh-after-backoff}", ev)
		}
		if authState.NeedsLogin() {
			t.Fatal("ErrRefreshOutcomeUnknown must not mark AuthState NeedsLogin")
		}

		mu.Lock()
		gotTimes := append([]time.Time(nil), callTimes...)
		mu.Unlock()
		wantGaps := []time.Duration{
			30 * time.Second,
			1 * time.Minute,
			2 * time.Minute,
			4 * time.Minute,
			8 * time.Minute,
			10 * time.Minute,
			10 * time.Minute,
		}
		if len(gotTimes) != len(wantGaps)+1 {
			t.Fatalf("Refresh calls = %d, want %d", len(gotTimes), len(wantGaps)+1)
		}
		for i, want := range wantGaps {
			got := gotTimes[i+1].Sub(gotTimes[i])
			if got != want {
				t.Errorf("gap %d = %v, want %v", i, got, want)
			}
		}

		cancel()
		if err := <-errCh; err != nil {
			t.Fatalf("runTokenRefresher error on cancel = %v, want nil", err)
		}
	})
}

func TestResolveStreamBearerTokenDoesNotPauseWhileRetrying_TerminalEncryption_AC303801(t *testing.T) {
	t.Setenv("BOSS_TEST_WORKOS_CLIENT_ID", "client")
	synctest.Test(t, func(t *testing.T) {
		var lockMu sync.Mutex
		withTokenRefreshHooks(t, &lockMu)

		ring := &fakeKeychain{record: &keychainTokens{
			RefreshToken:  "persisted-refresh",
			Email:         "dave@example.com",
			NeedsRelogin:  true,
			ReloginReason: reloginReasonRefreshOutcomeUnknown,
		}}
		ring.install(t)

		var calls atomic.Int32
		refreshWorkOSTokenFn = func(context.Context, string, string) (*keychainTokens, error) {
			if calls.Add(1) == 1 {
				return nil, fmt.Errorf("%w: timeout", ErrRefreshOutcomeUnknown)
			}
			return &keychainTokens{
				AccessToken:  "opener-recovered-jwt",
				RefreshToken: "opener-recovered-refresh",
				ExpiresAt:    time.Now().Add(time.Hour),
			}, nil
		}

		p := &KeychainTokenProvider{clientIDEnv: "BOSS_TEST_WORKOS_CLIENT_ID"}
		p.Reload()
		authState := NewAuthState()
		logger := zerolog.Nop()

		if jwt := resolveStreamBearerToken(context.Background(), p, "", authState, &logger, "", true); jwt != "" {
			t.Fatalf("first dial jwt = %q, want empty while retrying", jwt)
		}
		if authState.NeedsLogin() {
			t.Fatal("DaemonStream opener marked NeedsLogin while retrying unknown outcome")
		}

		if jwt := resolveStreamBearerToken(context.Background(), p, "", authState, &logger, "terminal: ", false); jwt != "" {
			t.Fatalf("terminal dial jwt = %q, want empty while in backoff", jwt)
		}
		if authState.NeedsLogin() {
			t.Fatal("TerminalStream opener marked NeedsLogin while retrying unknown outcome")
		}
		if got := calls.Load(); got != 1 {
			t.Fatalf("WorkOS calls during backoff = %d, want 1", got)
		}

		time.Sleep(refreshRetryInitialBackoff)
		jwt := resolveStreamBearerToken(context.Background(), p, "", authState, &logger, "", true)
		if jwt != "opener-recovered-jwt" {
			t.Fatalf("recovered dial jwt = %q, want opener-recovered-jwt", jwt)
		}
		if authState.NeedsLogin() {
			t.Fatal("AuthState should remain OK after recovery")
		}
	})
}

func TestKeychainTokenProviderAdoptingNewerTokenClearsStaleRetryFlags(t *testing.T) {
	t.Run("pre-lock adoption gets full replay budget", func(t *testing.T) {
		t.Setenv("BOSS_TEST_WORKOS_CLIENT_ID", "client")
		synctest.Test(t, func(t *testing.T) {
			var lockMu sync.Mutex
			withTokenRefreshHooks(t, &lockMu)

			ring := &fakeKeychain{record: &keychainTokens{
				AccessToken:  "old-access",
				RefreshToken: "old-refresh",
				ExpiresAt:    time.Now().Add(-time.Minute),
			}}
			ring.install(t)

			var calls int
			refreshWorkOSTokenFn = func(_ context.Context, _, refreshTok string) (*keychainTokens, error) {
				calls++
				if refreshTok == "old-refresh" {
					return nil, fmt.Errorf("%w: timeout", ErrRefreshOutcomeUnknown)
				}
				if refreshTok != "newer-refresh" {
					t.Fatalf("unexpected refreshTok %q", refreshTok)
				}
				if calls == maxAmbiguousDispatches+1 {
					return nil, fmt.Errorf("%w: first attempt on newer token timed out", ErrRefreshOutcomeUnknown)
				}
				return &keychainTokens{
					AccessToken:  "newer-recovered",
					RefreshToken: "newer-rotated",
					ExpiresAt:    time.Now().Add(time.Hour),
				}, nil
			}

			p := testProvider(ring.snapshot())
			if _, err := p.Refresh(context.Background()); !errors.Is(err, ErrRefreshOutcomeUnknown) {
				t.Fatalf("initial Refresh error = %v, want ErrRefreshOutcomeUnknown", err)
			}
			if !p.IsRetryingRefresh() {
				t.Fatal("expected provider to enter retry backoff")
			}

			time.Sleep(refreshRetryInitialBackoff)
			if err := ring.save(&keychainTokens{
				AccessToken:  "newer-expired-access",
				RefreshToken: "newer-refresh",
				ExpiresAt:    time.Now().Add(-time.Minute),
			}); err != nil {
				t.Fatal(err)
			}

			tok, err := p.Refresh(context.Background())
			if err != nil || tok != "newer-recovered" {
				t.Fatalf("Refresh after pre-lock adoption = (%q, %v), want (newer-recovered, nil)", tok, err)
			}
			if calls != maxAmbiguousDispatches+2 {
				t.Fatalf("WorkOS calls = %d, want %d (replayed newer token in grace window)", calls, maxAmbiguousDispatches+2)
			}
			if p.IsRetryingRefresh() {
				t.Fatal("IsRetryingRefresh = true, want false")
			}
		})
	})

	t.Run("pre-lock adoption during startup recovery does not enter retry backoff on transient error", func(t *testing.T) {
		t.Setenv("BOSS_TEST_WORKOS_CLIENT_ID", "client")
		var lockMu sync.Mutex
		withTokenRefreshHooks(t, &lockMu)

		ring := &fakeKeychain{record: &keychainTokens{
			RefreshToken:  "persisted-refresh",
			Email:         "dave@example.com",
			NeedsRelogin:  true,
			ReloginReason: reloginReasonRefreshOutcomeUnknown,
		}}
		ring.install(t)

		p := &KeychainTokenProvider{clientIDEnv: "BOSS_TEST_WORKOS_CLIENT_ID"}
		p.Reload()
		if !p.NeedsStartupRefresh() {
			t.Fatal("expected NeedsStartupRefresh() == true")
		}

		if err := ring.save(&keychainTokens{
			AccessToken:  "newer-expired-access",
			RefreshToken: "newer-refresh",
			ExpiresAt:    time.Now().Add(-time.Minute),
		}); err != nil {
			t.Fatal(err)
		}

		transientErr := errors.New("refresh failed (HTTP 503)")
		refreshWorkOSTokenFn = func(_ context.Context, _, refreshTok string) (*keychainTokens, error) {
			if refreshTok != "newer-refresh" {
				t.Fatalf("refreshTok = %q, want newer-refresh", refreshTok)
			}
			return nil, transientErr
		}

		_, err := p.Refresh(context.Background())
		if !errors.Is(err, transientErr) {
			t.Fatalf("Refresh error = %v, want %v", err, transientErr)
		}
		if p.IsRetryingRefresh() {
			t.Fatal("plain transient error on adopted newer token entered retry backoff")
		}
		if p.NeedsStartupRefresh() {
			t.Fatal("NeedsStartupRefresh stayed true after adopting newer token")
		}
	})

	t.Run("in-loop supersede adoption does not enter retry backoff on transient error", func(t *testing.T) {
		t.Setenv("BOSS_TEST_WORKOS_CLIENT_ID", "client")
		synctest.Test(t, func(t *testing.T) {
			var lockMu sync.Mutex
			withTokenRefreshHooks(t, &lockMu)

			ring := &fakeKeychain{record: &keychainTokens{
				AccessToken:  "old-access",
				RefreshToken: "old-refresh",
				ExpiresAt:    time.Now().Add(-time.Minute),
			}}
			ring.install(t)

			p := testProvider(ring.snapshot())
			transientErr := errors.New("refresh failed (HTTP 503)")
			var calls int
			refreshWorkOSTokenFn = func(_ context.Context, _, refreshTok string) (*keychainTokens, error) {
				calls++
				if calls <= maxAmbiguousDispatches {
					return nil, fmt.Errorf("%w: timeout", ErrRefreshOutcomeUnknown)
				}
				if refreshTok == "old-refresh" {
					if err := ring.save(&keychainTokens{
						AccessToken:  "newer-expired-access",
						RefreshToken: "newer-refresh",
						ExpiresAt:    time.Now().Add(-time.Minute),
					}); err != nil {
						t.Fatal(err)
					}
					return nil, fmt.Errorf("refresh failed (HTTP 400): %w", ErrRefreshTokenRejected)
				}
				if refreshTok != "newer-refresh" {
					t.Fatalf("refreshTok = %q, want newer-refresh", refreshTok)
				}
				return nil, transientErr
			}

			if _, err := p.Refresh(context.Background()); !errors.Is(err, ErrRefreshOutcomeUnknown) {
				t.Fatalf("initial Refresh error = %v, want ErrRefreshOutcomeUnknown", err)
			}
			time.Sleep(refreshRetryInitialBackoff)

			_, err := p.Refresh(context.Background())
			if !errors.Is(err, transientErr) {
				t.Fatalf("Refresh after supersede error = %v, want %v", err, transientErr)
			}
			if p.IsRetryingRefresh() {
				t.Fatal("plain transient error on superseded newer token entered retry backoff")
			}
		})
	})
}

func TestResolveStreamBearerTokenWithholdsExpiredJWTWhileRetrying(t *testing.T) {
	t.Setenv("BOSS_TEST_WORKOS_CLIENT_ID", "client")
	synctest.Test(t, func(t *testing.T) {
		var lockMu sync.Mutex
		withTokenRefreshHooks(t, &lockMu)

		ring := &fakeKeychain{record: &keychainTokens{
			AccessToken:  "expiring-jwt",
			RefreshToken: "old-refresh",
			ExpiresAt:    time.Now().Add(20 * time.Second),
			Email:        "dave@example.com",
		}}
		ring.install(t)

		var calls atomic.Int32
		refreshWorkOSTokenFn = func(context.Context, string, string) (*keychainTokens, error) {
			if calls.Add(1) <= maxAmbiguousDispatches {
				return nil, fmt.Errorf("%w: timeout", ErrRefreshOutcomeUnknown)
			}
			return &keychainTokens{
				AccessToken:  "fresh-jwt",
				RefreshToken: "fresh-refresh",
				ExpiresAt:    time.Now().Add(time.Hour),
			}, nil
		}

		p := testProvider(ring.snapshot())
		authState := NewAuthState()
		var logs bytes.Buffer
		logger := zerolog.New(&logs)

		// While the cached JWT is still unexpired, retrying keeps it usable.
		if jwt := resolveStreamBearerToken(context.Background(), p, "", authState, &logger, "", true); jwt != "expiring-jwt" {
			t.Fatalf("unexpired retrying jwt = %q, want expiring-jwt", jwt)
		}
		if !p.IsRetryingRefresh() || authState.NeedsLogin() {
			t.Fatalf("state while unexpired = (retrying=%v, needsLogin=%v)", p.IsRetryingRefresh(), authState.NeedsLogin())
		}

		// Once the JWT expires during backoff, resolveStreamBearerToken must not
		// hand back the expired JWT, fall back to a stale startup JWT, or spam
		// reload warnings.
		time.Sleep(25 * time.Second)
		logs.Reset()
		if jwt := resolveStreamBearerToken(context.Background(), p, "stale-startup-jwt", authState, &logger, "", true); jwt != "" {
			t.Fatalf("expired retrying jwt = %q, want empty", jwt)
		}
		if jwt := resolveStreamBearerToken(context.Background(), p, "stale-startup-jwt", authState, &logger, "terminal: ", false); jwt != "" {
			t.Fatalf("terminal expired retrying jwt = %q, want empty", jwt)
		}
		if authState.NeedsLogin() {
			t.Fatal("expired retrying token must not mark NeedsLogin")
		}
		if strings.Contains(logs.String(), "token refresh failed; reloading keychain") {
			t.Fatalf("backoff reload emitted warning: %s", logs.String())
		}
		if got := calls.Load(); got != maxAmbiguousDispatches {
			t.Fatalf("WorkOS calls during backoff = %d, want %d", got, maxAmbiguousDispatches)
		}

		// Once backoff elapses, Refresh recovers and hands back the fresh JWT.
		time.Sleep(5 * time.Second)
		if jwt := resolveStreamBearerToken(context.Background(), p, "stale-startup-jwt", authState, &logger, "", true); jwt != "fresh-jwt" {
			t.Fatalf("post-backoff jwt = %q, want fresh-jwt", jwt)
		}
		if authState.NeedsLogin() || p.IsRetryingRefresh() {
			t.Fatalf("state after recovery = (needsLogin=%v, retrying=%v)", authState.NeedsLogin(), p.IsRetryingRefresh())
		}
	})
}

func TestResolveStreamBearerTokenDoesNotFallBackToStartupJWTOnFirstExpiredRetry(t *testing.T) {
	t.Setenv("BOSS_TEST_WORKOS_CLIENT_ID", "client")
	synctest.Test(t, func(t *testing.T) {
		var lockMu sync.Mutex
		withTokenRefreshHooks(t, &lockMu)

		ring := &fakeKeychain{record: &keychainTokens{
			AccessToken:  "expired-jwt",
			RefreshToken: "old-refresh",
			ExpiresAt:    time.Now().Add(-time.Minute),
			Email:        "dave@example.com",
		}}
		ring.install(t)

		refreshWorkOSTokenFn = func(context.Context, string, string) (*keychainTokens, error) {
			return nil, fmt.Errorf("%w: timeout", ErrRefreshOutcomeUnknown)
		}

		p := testProvider(ring.snapshot())
		authState := NewAuthState()
		logger := zerolog.Nop()

		if jwt := resolveStreamBearerToken(context.Background(), p, "stale-startup-jwt", authState, &logger, "", true); jwt != "" {
			t.Fatalf("first expired retry jwt = %q, want empty", jwt)
		}
		if !p.IsRetryingRefresh() || authState.NeedsLogin() {
			t.Fatalf("state after first expired retry = (retrying=%v, needsLogin=%v)", p.IsRetryingRefresh(), authState.NeedsLogin())
		}
	})
}

func TestStreamClientDoesNotDialDuringRefreshRetryBackoffWithExpiredJWT(t *testing.T) {
	t.Setenv("BOSS_TEST_WORKOS_CLIENT_ID", "client")
	synctest.Test(t, func(t *testing.T) {
		var lockMu sync.Mutex
		withTokenRefreshHooks(t, &lockMu)

		ring := &fakeKeychain{record: &keychainTokens{
			AccessToken:  "expired-jwt",
			RefreshToken: "old-refresh",
			ExpiresAt:    time.Now().Add(-time.Minute),
			Email:        "dave@example.com",
		}}
		ring.install(t)

		var calls atomic.Int32
		refreshWorkOSTokenFn = func(context.Context, string, string) (*keychainTokens, error) {
			if calls.Add(1) <= maxAmbiguousDispatches+1 {
				return nil, fmt.Errorf("%w: timeout", ErrRefreshOutcomeUnknown)
			}
			return &keychainTokens{
				AccessToken:  "fresh-jwt",
				RefreshToken: "fresh-refresh",
				ExpiresAt:    time.Now().Add(time.Hour),
			}, nil
		}

		p := testProvider(ring.snapshot())
		if _, err := p.Refresh(context.Background()); !errors.Is(err, ErrRefreshOutcomeUnknown) {
			t.Fatalf("initial Refresh error = %v, want ErrRefreshOutcomeUnknown", err)
		}

		authState := NewAuthState()
		opener := &countingOpener{openCh: make(chan struct{}, 8)}
		client := NewStreamClient(StreamClientConfig{
			CloudControl:  fixedCloudControl("full"),
			Opener:        opener,
			TokenProvider: p,
			AuthState:     authState,
			Events:        NewStreamBus(zerolog.Nop()),
			Logger:        zerolog.Nop(),
		})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan struct{})
		go func() {
			defer close(done)
			client.Run(ctx)
		}()

		// First backoff (30s) fails probe -> enters 1m backoff. Stay quiet for 59s.
		time.Sleep(refreshRetryInitialBackoff + 59*time.Second)
		synctest.Wait()
		if len(opener.openCh) != 0 {
			t.Fatalf("DaemonStream dialed %d time(s) during refresh retry backoff with expired JWT, want 0", len(opener.openCh))
		}
		if authState.NeedsLogin() {
			t.Fatal("backoff must not mark AuthState NeedsLogin")
		}
		if got := calls.Load(); got != maxAmbiguousDispatches+1 {
			t.Fatalf("WorkOS calls = %d, want %d", got, maxAmbiguousDispatches+1)
		}

		// Final second of 1m backoff elapses -> probe recovers -> DaemonStream dials.
		time.Sleep(1 * time.Second)
		synctest.Wait()
		if len(opener.openCh) == 0 {
			t.Fatal("DaemonStream did not dial after refresh recovered")
		}
		if p.Token() != "fresh-jwt" || p.IsRetryingRefresh() {
			t.Fatalf("provider state after recovery = (token=%q, retrying=%v)", p.Token(), p.IsRetryingRefresh())
		}

		cancel()
		<-done
	})
}

func TestTokenRefresherFollowsProviderNextRetryAtWithoutDrift(t *testing.T) {
	t.Setenv("BOSS_TEST_WORKOS_CLIENT_ID", "client")
	synctest.Test(t, func(t *testing.T) {
		var lockMu sync.Mutex
		withTokenRefreshHooks(t, &lockMu)

		start := time.Now()
		ring := &fakeKeychain{record: &keychainTokens{
			AccessToken:  "expiring-jwt",
			RefreshToken: "old-refresh",
			ExpiresAt:    start.Add(45 * time.Second),
			Email:        "dave@example.com",
		}}
		ring.install(t)

		var calls atomic.Int32
		var probeAt time.Time
		refreshWorkOSTokenFn = func(context.Context, string, string) (*keychainTokens, error) {
			if calls.Add(1) <= maxAmbiguousDispatches {
				return nil, fmt.Errorf("%w: timeout", ErrRefreshOutcomeUnknown)
			}
			probeAt = time.Now()
			return &keychainTokens{
				AccessToken:  "recovered-before-expiry",
				RefreshToken: "new-refresh",
				ExpiresAt:    time.Now().Add(time.Hour),
			}, nil
		}

		// Provider enters 30s backoff at t=0 (nextRetryAt = t+30s, expiresAt = t+45s).
		p := testProvider(ring.snapshot())
		if _, err := p.Refresh(context.Background()); !errors.Is(err, ErrRefreshOutcomeUnknown) {
			t.Fatalf("initial Refresh error = %v, want ErrRefreshOutcomeUnknown", err)
		}

		// Refresher starts at t=10s and first hits retryBackoffError at t=15s (15s remaining).
		// Without aligning to provider.nextRetryAt, it would sleep 30s past expiresAt (t=45s)
		// and tear down the stream instead of probing at t=30s.
		time.Sleep(10 * time.Second)
		client := NewStreamClient(StreamClientConfig{
			CloudControl:     fixedCloudControl("full"),
			TokenProvider:    p,
			AuthState:        NewAuthState(),
			Logger:           zerolog.Nop(),
			RefreshInterval:  5 * time.Second,
			RefreshThreshold: time.Hour,
		})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		outbound := make(chan *pb.DaemonEvent, 4)
		errCh := make(chan error, 1)
		go func() {
			errCh <- client.runTokenRefresher(ctx, outbound)
		}()

		ev := <-outbound
		if tr := ev.GetTokenRefresh(); tr == nil || tr.GetAccessToken() != "recovered-before-expiry" {
			t.Fatalf("emitted event = %v, want TokenRefresh{recovered-before-expiry}", ev)
		}
		if elapsed := probeAt.Sub(start); elapsed != refreshRetryInitialBackoff {
			t.Fatalf("probe fired at +%v, want +%v (provider nextRetryAt)", elapsed, refreshRetryInitialBackoff)
		}
		if got := calls.Load(); got != maxAmbiguousDispatches+1 {
			t.Fatalf("WorkOS calls = %d, want %d", got, maxAmbiguousDispatches+1)
		}

		cancel()
		if err := <-errCh; err != nil {
			t.Fatalf("runTokenRefresher error on cancel = %v, want nil", err)
		}
	})
}

func TestMarkOKWakesBothStreamsSleepingInRefreshRetryBackoff(t *testing.T) {
	t.Setenv("BOSS_TEST_WORKOS_CLIENT_ID", "client")
	synctest.Test(t, func(t *testing.T) {
		var lockMu sync.Mutex
		withTokenRefreshHooks(t, &lockMu)

		ring := &fakeKeychain{record: &keychainTokens{
			AccessToken:  "expired-jwt",
			RefreshToken: "old-refresh",
			ExpiresAt:    time.Now().Add(-time.Minute),
			Email:        "dave@example.com",
		}}
		ring.install(t)

		refreshWorkOSTokenFn = func(context.Context, string, string) (*keychainTokens, error) {
			return nil, fmt.Errorf("%w: timeout", ErrRefreshOutcomeUnknown)
		}

		p := testProvider(ring.snapshot())
		if _, err := p.Refresh(context.Background()); !errors.Is(err, ErrRefreshOutcomeUnknown) {
			t.Fatalf("initial Refresh error = %v, want ErrRefreshOutcomeUnknown", err)
		}
		if !p.IsRetryingRefresh() {
			t.Fatal("expected provider to enter refresh retry backoff")
		}

		authState := NewAuthState()
		daemonOpener := &countingOpener{openCh: make(chan struct{}, 8)}
		daemonClient := NewStreamClient(StreamClientConfig{
			CloudControl:  fixedCloudControl("full"),
			Opener:        daemonOpener,
			TokenProvider: p,
			AuthState:     authState,
			Events:        NewStreamBus(zerolog.Nop()),
			Logger:        zerolog.Nop(),
		})
		termOpener := &fakeTerminalOpener{}
		termClient := NewTerminalStreamClient(TerminalStreamClientConfig{
			TargetObjects: dispatcherTargetFixture{},
			CloudControl:  fixedCloudControl("full"),
			Opener:        termOpener,
			TokenProvider: p,
			AuthState:     authState,
			Chats:         &fakeChatLookup{},
			TmuxClient:    tmux.NewClient(tmux.WithCommandFactory((&recordingCmdFactory{}).factory)),
			Logger:        zerolog.Nop(),
		})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		daemonDone := make(chan struct{})
		go func() {
			defer close(daemonDone)
			daemonClient.Run(ctx)
		}()
		termDone := make(chan struct{})
		go func() {
			defer close(termDone)
			_ = termClient.Run(ctx)
		}()

		synctest.Wait()
		if len(daemonOpener.openCh) != 0 || termOpener.calls() != 0 {
			t.Fatalf("streams dialed while in backoff: daemon=%d term=%d", len(daemonOpener.openCh), termOpener.calls())
		}
		if authState.NeedsLogin() {
			t.Fatal("NeedsLogin = true while retrying, want false")
		}

		// Simulate NotifyLogin after boss login when proactive re-register fails:
		// ReloadResult loads fresh credentials and MarkOK runs without Reconnect
		// or CycleStream. Both streams must wake immediately without sleeping
		// out the refresh retry backoff.
		if err := ring.save(&keychainTokens{
			AccessToken:  "fresh-login-jwt",
			RefreshToken: "fresh-login-refresh",
			ExpiresAt:    time.Now().Add(time.Hour),
			Email:        "dave@example.com",
		}); err != nil {
			t.Fatal(err)
		}
		p.ReloadResult()
		if p.IsRetryingRefresh() {
			t.Fatal("ReloadResult did not clear retryingRefresh")
		}
		if authState.MarkOK() {
			t.Fatal("MarkOK returned true when NeedsLogin was false")
		}

		synctest.Wait()
		if len(daemonOpener.openCh) == 0 {
			t.Fatal("DaemonStream did not wake immediately on MarkOK during refresh retry backoff")
		}
		if termOpener.calls() == 0 {
			t.Fatal("TerminalStream did not wake immediately on MarkOK during refresh retry backoff")
		}

		cancel()
		<-daemonDone
		<-termDone
	})
}
