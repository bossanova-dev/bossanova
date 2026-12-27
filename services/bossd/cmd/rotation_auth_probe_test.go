package main

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/rotation"
	"github.com/recurser/bossd/internal/session"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
)

// TestAuthProbeConfirmsInvalidation pins the auth-path classification used by the
// AuthProbe seam wiring (BOS-316): a typed 401 arrives from the claude plugin as
// a gRPC codes.Unauthenticated status wrapped once by fmt.Errorf(... %w). It must
// be recognised through the %w chain (never via the error string), while a nil
// error (healthy/limited snapshot) and any other gRPC code are NOT auth
// invalidations.
func TestAuthProbeConfirmsInvalidation(t *testing.T) {
	authErr := grpcstatus.Error(codes.Unauthenticated, "ROTATION_KIND_AUTH_INVALIDATED")
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil error (healthy snapshot) is not an auth invalidation", err: nil, want: false},
		{name: "bare Unauthenticated status confirms", err: authErr, want: true},
		{
			name: "wrapped Unauthenticated status confirms through %w chain",
			err:  fmt.Errorf("plugin ProbeRateLimit: %w", authErr),
			want: true,
		},
		{
			name: "double-wrapped Unauthenticated status confirms",
			err:  fmt.Errorf("outer: %w", fmt.Errorf("plugin ProbeRateLimit: %w", authErr)),
			want: true,
		},
		{
			name: "non-auth gRPC code does not confirm",
			err:  fmt.Errorf("probe: %w", grpcstatus.Error(codes.Unavailable, "plugin down")),
			want: false,
		},
		{
			name: "plain error (no gRPC status) does not confirm",
			err:  errors.New("unauthenticated"), // string mentions auth but carries no status
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := authProbeConfirmsInvalidation(tt.err); got != tt.want {
				t.Fatalf("authProbeConfirmsInvalidation(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

// A probe that never read the credential is inconclusive, so the rotator never
// respawns a pane on it. An Anthropic OAuth token's unsupported probe did reach
// Anthropic and stays healthy, which keeps the BOS-482 respawn in place.
func TestAuthProbeResult_UnsupportedProbeIsInconclusive_Accounts_AC301502(t *testing.T) {
	authErr := fmt.Errorf("probe: %w", grpcstatus.Error(codes.Unauthenticated, "ROTATION_KIND_AUTH_INVALIDATED"))
	fetched := time.Now()
	tests := []struct {
		name       string
		thirdParty bool
		snap       domain.UsageSnapshot
		err        error
		want       rotation.AuthProbeResult
	}{
		{name: "active probe is healthy", snap: domain.UsageSnapshot{Status: "RATE_LIMIT_PLAN_STATUS_ACTIVE", FetchedAt: &fetched}, want: rotation.AuthProbeHealthy},
		{name: "Anthropic account's unsupported probe is healthy", snap: domain.UsageSnapshot{Status: "RATE_LIMIT_PLAN_STATUS_UNSUPPORTED", FetchedAt: &fetched}, want: rotation.AuthProbeHealthy},
		{name: "third-party account's unsupported probe is unknown", thirdParty: true, snap: domain.UsageSnapshot{Status: "RATE_LIMIT_PLAN_STATUS_UNSUPPORTED", FetchedAt: &fetched}, want: rotation.AuthProbeUnknown},
		{name: "zero snapshot (nothing probed) is unknown", snap: domain.UsageSnapshot{}, want: rotation.AuthProbeUnknown},
		{name: "typed 401 confirms", err: authErr, want: rotation.AuthProbeConfirmed401},
		{name: "other error is unknown", err: errors.New("plugin down"), want: rotation.AuthProbeUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := authProbeResult(tt.thirdParty, tt.snap, tt.err); got != tt.want {
				t.Fatalf("authProbeResult = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestMapRotationSwitchError pins the adapter that translates a session.SwitchAgentAccount
// error into the sentinels the chat rotator classifies on (BOS-981). This is the joint
// that makes the cap-burn fix work end to end: without the ErrSwitchNotAttempted tag
// the rotator cannot tell "refused, nothing consumed" from "attempted and failed", and
// without ErrSwitchAgentAccountIneligible it cannot tell that the remedy is a rotation.
func TestMapRotationSwitchError(t *testing.T) {
	// The exact production shape: SwitchAgentAccount refuses a same-account respawn because
	// the bound account is disabled, before it touches the pane.
	disabledRefusal := fmt.Errorf("%w: %w: account %q is disabled",
		session.ErrSwitchNotAttempted, session.ErrAgentAccountDisabled, "agent.yuki@kamik.ai")

	tests := []struct {
		name           string
		err            error
		wantAborted    bool
		wantNotAttempt bool
		wantIneligible bool
		wantBusy       bool
	}{
		{name: "nil stays nil"},
		{
			name:        "mid-turn refusal maps to the fail-safe abort sentinel",
			err:         fmt.Errorf("%w: %w; confirm/--force to interrupt", session.ErrSwitchNotAttempted, session.ErrChatMidTurn),
			wantAborted: true,
		},
		{
			name:           "disabled bound account is not-attempted AND ineligible",
			err:            disabledRefusal,
			wantNotAttempt: true,
			wantIneligible: true,
		},
		{
			name:           "health-failed target is not-attempted AND ineligible",
			err:            fmt.Errorf("%w: %w: account %q", session.ErrSwitchNotAttempted, session.ErrAgentAccountFailed, "sick"),
			wantNotAttempt: true,
			wantIneligible: true,
		},
		{
			// The daemon-owned credential maintainer can bench the BOUND account between
			// the auth probe and the same-account respawn, so the automatic path reaches
			// this refusal too; without the mapping the rotator misses its remedy.
			name: "auth-invalid target is not-attempted AND ineligible",
			err: fmt.Errorf("%w: %w: account %q; re-authenticate it before switching",
				session.ErrSwitchNotAttempted, session.ErrAgentAccountAuthInvalid, "stale-creds"),
			wantNotAttempt: true,
			wantIneligible: true,
		},
		{
			name:           "cooling target is not-attempted AND ineligible",
			err:            fmt.Errorf("%w: %w: account %q is cooling", session.ErrSwitchNotAttempted, session.ErrAgentAccountCooling, "cool"),
			wantNotAttempt: true,
			wantIneligible: true,
		},
		{
			name:           "a chat that is being typed into is not-attempted AND busy",
			err:            fmt.Errorf("%w: %w", session.ErrSwitchNotAttempted, session.ErrChatBusy),
			wantNotAttempt: true,
			wantBusy:       true,
		},
		{
			name:           "other pre-pane-touch refusal is not-attempted only",
			err:            fmt.Errorf("%w: get agent chat agent-1: boom", session.ErrSwitchNotAttempted),
			wantNotAttempt: true,
		},
		{
			name: "an error raised after the pane was touched passes through untagged",
			err:  errors.New("respawn chat: boom"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := mapRotationSwitchError(tc.err)
			if tc.err == nil {
				if got != nil {
					t.Fatalf("mapRotationSwitchError(nil) = %v, want nil", got)
				}
				return
			}
			if aborted := errors.Is(got, rotation.ErrSwitchAborted); aborted != tc.wantAborted {
				t.Errorf("ErrSwitchAborted = %v, want %v (got %v)", aborted, tc.wantAborted, got)
			}
			if na := errors.Is(got, rotation.ErrSwitchNotAttempted); na != tc.wantNotAttempt {
				t.Errorf("ErrSwitchNotAttempted = %v, want %v (got %v)", na, tc.wantNotAttempt, got)
			}
			if ie := errors.Is(got, rotation.ErrSwitchAgentAccountIneligible); ie != tc.wantIneligible {
				t.Errorf("ErrSwitchAgentAccountIneligible = %v, want %v (got %v)", ie, tc.wantIneligible, got)
			}
			if busy := errors.Is(got, rotation.ErrSwitchBusy); busy != tc.wantBusy {
				t.Errorf("ErrSwitchBusy = %v, want %v (got %v)", busy, tc.wantBusy, got)
			}
			if tc.wantNotAttempt {
				// The original cause must survive so the audit detail can name it.
				if !errors.Is(got, tc.err) {
					t.Errorf("mapped error dropped the original cause: %v", got)
				}
			}
		})
	}
}
