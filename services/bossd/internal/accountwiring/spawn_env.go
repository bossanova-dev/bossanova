package accountwiring

import (
	"context"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/models"

	"github.com/recurser/bossd/internal/account"
)

// SpawnEnvResolver adapts *account.Resolver to the session-aware spawn-env seam
// (Resolve(ctx, sess) (map[string]string, error)) consumed by the session
// Lifecycle and the plugin HostService. It never logs env values.
type SpawnEnvResolver struct {
	resolver *account.Resolver
	log      zerolog.Logger
	// readyClaude prepares Claude Code to start on an account it was not signed
	// in to itself; nil leaves it as it is.
	readyClaude func() error
}

// NewSpawnEnvResolver wraps resolver. A nil resolver yields an adapter whose
// Resolve always returns nil (system-default binding).
func NewSpawnEnvResolver(resolver *account.Resolver, log zerolog.Logger) *SpawnEnvResolver {
	return &SpawnEnvResolver{resolver: resolver, log: log}
}

// WithReadyClaude runs ready before each Claude spawn on a managed account.
func (r *SpawnEnvResolver) WithReadyClaude(ready func() error) *SpawnEnvResolver {
	r.readyClaude = ready
	return r
}

// Resolve returns the per-account spawn env for sess, or nil for the
// system-default (account 0) binding.
//
// BOS-1142: a resolver error is PROPAGATED, not swallowed. The old behaviour
// downgraded the spawn to the agent CLI's ambient login, so a session bound to a
// managed account quietly ran on somebody else's identity with only a log line
// to say so. The returned error carries account.InjectionOutcome, so a caller
// can tell an unusable credential from a binding it could not evaluate without
// matching on error text.
func (r *SpawnEnvResolver) Resolve(ctx context.Context, sess *models.Session) (map[string]string, error) {
	if r == nil || sess == nil {
		return nil, nil
	}
	accountID := deref(sess.AccountID)
	if r.resolver == nil {
		// BOS-1142: an unwired resolver says nothing about the credential, so
		// the guard has to read the binding before it decides. An UNBOUND
		// session still degrades — account 0 is the runtime it asked for, and
		// the plan's degrade-site table keeps that shape. A session BOUND to a
		// managed account must not spawn on the agent CLI's ambient login just
		// because this daemon was assembled without a resolver: that is the
		// same silent identity substitution the fail-closed policy repealed.
		// Classified undetermined, matching resolveSpawnEnv's own nil-registry
		// branch — wiring absent is could-not-evaluate, never "credential bad".
		if accountID == account.SystemDefaultAgentAccountID {
			return nil, nil
		}
		err := &account.InjectionError{
			AccountID: accountID,
			Provider:  sess.AgentName,
			Outcome:   account.InjectionOutcomeUndetermined,
			Reason:    "account spawn-env resolver is not configured; cannot resolve the bound account",
		}
		r.log.Error().Err(err).Str("agent", sess.AgentName).
			Str("account_id", accountID).Str("provider", sess.AgentName).
			Str("injection_outcome", string(account.InjectionOutcomeUndetermined)).
			Msg("account: spawn env resolver not wired; refusing to spawn a bound session on the ambient CLI login")
		return nil, err
	}
	env, err := r.resolver.ResolveSpawnEnv(ctx, accountID, sess.AgentName, time.Now())
	if err != nil {
		r.log.Error().Err(err).Str("agent", sess.AgentName).
			Str("account_id", accountID).Str("provider", sess.AgentName).
			Str("injection_outcome", string(account.InjectionOutcomeOf(err))).
			Msg("account: resolve spawn env failed; refusing to spawn on the ambient CLI login")
		return nil, err
	}
	if r.readyClaude != nil && accountID != account.SystemDefaultAgentAccountID && (sess.AgentName == "" || sess.AgentName == "claude") {
		if err := r.readyClaude(); err != nil {
			r.log.Warn().Err(err).Msg("could not mark Claude Code's first run as done; its first chat may wait on that screen")
		}
	}
	return env, nil
}
