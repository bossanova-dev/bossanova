package session

import (
	"context"
	"fmt"
	"maps"
	"time"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/account"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/rotation"
)

type companionProxyRegistrar interface {
	TokenForCompanion(sessionID, initialAccountID string) string
	CompanionAgentAccount(sessionID string) (string, bool)
	RebindCompanion(sessionID, accountID string)
}

// SetCompanionProxyRegistrar enables managed Claude children of non-Claude agents.
func (l *Lifecycle) SetCompanionProxyRegistrar(r companionProxyRegistrar) { l.companionRegistrar = r }

// SetPoolAgentAccountResolver injects the picker that binds a companion to the best
// account of a vendor pool. Wired in production to account.Resolver.PickInPool.
func (l *Lifecycle) SetPoolAgentAccountResolver(r func(ctx context.Context, provider, pool, model, exclude string, now time.Time) (string, error)) {
	l.poolAgentAccountResolver = r
}

// CompanionProxyAvailable reports whether a non-Claude spawn can put its Claude
// children behind the failover proxy. A vendor pool needs it: the pool's key
// never enters a child env, so without the proxy the children could only run on
// the machine's own Claude login.
func (l *Lifecycle) CompanionProxyAvailable() bool {
	return l != nil && l.companionRegistrar != nil && l.proxyPort != 0 && l.failoverProxyEnabled()
}

// companionPool is the vendor pool the Claude children of sess's non-Claude
// agent run on: the session's subagent pool when it names one. "" is the
// default Anthropic pool, which is also what "anthropic" means here. The
// binding lives on the session row, so every agent a session hosts shares it;
// the account in the pool is the companion token's own binding, which follows
// rotation.
func companionPool(sess *models.Session) string {
	if sess == nil || sess.SubagentPool == models.AnthropicPool {
		return ""
	}
	return sess.SubagentPool
}

// ApplyCompanionProxyEnv adds a proxy-only Claude environment without changing the spawned agent's account.
// A missing companion account never prevents the parent agent from starting.
//
// When the session's subagent pool names a vendor pool the children run on that
// pool instead: the overlay also carries the pool's model ids, never its key.
// That choice is never softened. A spawn with no proxy in front of it is
// refused, and a pool with no usable key gets a token bound to nothing, so its
// children get the proxy's own 401 instead of an Anthropic login.
func (l *Lifecycle) ApplyCompanionProxyEnv(ctx context.Context, sess *models.Session, spawnAgent string, base map[string]string) (map[string]string, error) {
	if l == nil || sess == nil || proxyAgentName(spawnAgent) == string(domain.AgentAccountProviderClaude) {
		return base, nil
	}
	pool := companionPool(sess)
	if !l.CompanionProxyAvailable() {
		if pool != "" {
			return nil, account.RefuseUnproxiedCompanion(proxyAgentName(spawnAgent), pool)
		}
		return base, nil
	}
	accountID, modelEnv, err := l.companionSpawnAccount(ctx, sess.ID, pool)
	if err != nil {
		if pool == "" {
			l.logger.Warn().Str("session", sess.ID).Msg("companion proxy: managed Claude account unavailable; leaving child environment unchanged")
			return base, nil
		}
		l.logger.Warn().Err(err).Str("session", sess.ID).Str("pool", pool).Msg("companion proxy: pool has no usable account; its Claude children will be refused")
		accountID, modelEnv = "", nil
		if cur, ok := l.companionRegistrar.CompanionAgentAccount(sess.ID); ok && cur != "" {
			l.companionRegistrar.RebindCompanion(sess.ID, "")
		}
	}
	token := l.companionRegistrar.TokenForCompanion(sess.ID, accountID)
	if token == "" {
		if pool != "" {
			return nil, account.RefuseUnproxiedCompanion(proxyAgentName(spawnAgent), pool)
		}
		return base, nil
	}
	env := maps.Clone(base)
	if env == nil {
		env = map[string]string{}
	}
	maps.Copy(env, modelEnv)
	env["ANTHROPIC_BASE_URL"] = fmt.Sprintf("http://127.0.0.1:%d/s/%s", l.proxyPort, token)
	env["ANTHROPIC_API_KEY"] = domain.SentinelAPIKey
	return env, nil
}

// companionSpawnAccount binds sessionID's Claude children to an account and
// returns it with the env that makes their model aliases resolve to the pool's
// ids (nil for Anthropic). pool "" is the Anthropic pool, bound to the
// provider's default; a vendor pool is bound to the best key in it.
func (l *Lifecycle) companionSpawnAccount(ctx context.Context, sessionID, pool string) (string, map[string]string, error) {
	if pool != "" {
		return l.companionPoolAccount(ctx, sessionID, pool)
	}
	accountID, bound := l.companionRegistrar.CompanionAgentAccount(sessionID)
	if !bound && l.defaultAccountResolver != nil {
		var err error
		accountID, err = l.defaultAccountResolver(ctx, string(domain.AgentAccountProviderClaude), "", time.Now())
		if err != nil {
			return "", nil, err
		}
	}
	if accountID == "" || l.accountGetter == nil || l.accountMaterializer == nil {
		return "", nil, fmt.Errorf("claude account unavailable")
	}
	next, replaced, err := l.InServiceAgentAccount(ctx, string(domain.AgentAccountProviderClaude), "", &accountID)
	if err != nil {
		return "", nil, err
	}
	if next == nil || *next == "" {
		return "", nil, fmt.Errorf("claude account unavailable")
	}
	acct, err := l.accountGetter(ctx, *next)
	if err != nil {
		return "", nil, err
	}
	// Companion children only run on the Anthropic pool unless the session named
	// a vendor pool (companionPoolAccount).
	if acct == nil || acct.Provider != domain.AgentAccountProviderClaude || acct.IsOutOfService() || acct.UpstreamName != "" {
		return "", nil, fmt.Errorf("claude account unavailable")
	}
	auth, err := l.accountMaterializer.UpstreamAuth(ctx, acct)
	if err != nil {
		return "", nil, err
	}
	if auth.OAuthToken() == "" {
		return "", nil, fmt.Errorf("claude bearer unavailable")
	}
	if replaced {
		l.companionRegistrar.RebindCompanion(sessionID, *next)
	}
	return *next, nil, nil
}

// companionPoolAccount is companionSpawnAccount for a vendor pool. The token's
// current binding stays while it is an in-service account of the pool; a
// removed, out-of-service or other-pool binding is replaced by the pool's best
// key, so a recoverable state never leaves the children without one. It never
// consults the Anthropic default, so a pool that is empty is an error and not
// an Anthropic account.
func (l *Lifecycle) companionPoolAccount(ctx context.Context, sessionID, pool string) (string, map[string]string, error) {
	if l.accountGetter == nil || l.accountMaterializer == nil {
		return "", nil, fmt.Errorf("pool %s: no account registry", pool)
	}
	bound, _ := l.companionRegistrar.CompanionAgentAccount(sessionID)
	accountID := bound
	acct := l.inServicePoolAccount(ctx, accountID, pool)
	if acct == nil {
		if l.poolAgentAccountResolver == nil {
			return "", nil, fmt.Errorf("pool %s: no picker wired", pool)
		}
		picked, err := l.poolAgentAccountResolver(ctx, string(domain.AgentAccountProviderClaude), pool, "", "", time.Now())
		if err != nil {
			return "", nil, fmt.Errorf("pick an account in pool %s: %w", pool, err)
		}
		if acct = l.inServicePoolAccount(ctx, picked, pool); acct == nil {
			return "", nil, fmt.Errorf("pool %s has no usable account", pool)
		}
		accountID = picked
	}
	auth, err := l.accountMaterializer.UpstreamAuth(ctx, acct)
	if err != nil {
		return "", nil, fmt.Errorf("pool %s: materialize account: %w", pool, err)
	}
	profile := auth.Profile()
	if profile == nil || profile.Name != pool {
		return "", nil, fmt.Errorf("pool %s: account %s resolved without that pool's profile", pool, accountID)
	}
	if accountID != bound {
		l.companionRegistrar.RebindCompanion(sessionID, accountID)
	}
	return accountID, domain.UpstreamModelEnv(profile), nil
}

// inServicePoolAccount returns the account with id when it is an in-service
// Claude account of the vendor pool, else nil.
func (l *Lifecycle) inServicePoolAccount(ctx context.Context, id, pool string) *domain.AgentAccount {
	if id == "" {
		return nil
	}
	acct, err := l.accountGetter(ctx, id)
	if err != nil || acct == nil || acct.Provider != domain.AgentAccountProviderClaude || acct.IsOutOfService() || acct.UpstreamName != pool {
		return nil
	}
	return acct
}

func (l *Lifecycle) currentCompanionBearer(ctx context.Context, sessionID string) (domain.UpstreamAuth, error) {
	if l.companionRegistrar == nil || l.accountGetter == nil || l.accountMaterializer == nil {
		return domain.UpstreamAuth{}, nil
	}
	id, ok := l.companionRegistrar.CompanionAgentAccount(sessionID)
	if !ok || id == "" {
		return domain.UpstreamAuth{}, fmt.Errorf("current bearer: companion %s has no bound account: %w", sessionID, domain.ErrUpstreamAuthAbsent)
	}
	return l.currentBearerForAccount(ctx, sessionID, id)
}

func (l *Lifecycle) prepareCompanionFailover(ctx context.Context, sessionID string, kind rotation.SignalKind, trigger string) (domain.FailoverResult, error) {
	if l.companionRegistrar == nil || l.rotationBinding == nil || l.rotationDecider == nil || l.accountMaterializer == nil {
		return domain.FailoverResult{}, nil
	}
	id, ok := l.companionRegistrar.CompanionAgentAccount(sessionID)
	if !ok || id == "" {
		return domain.FailoverResult{}, nil
	}
	sess := &models.Session{ID: sessionID, AgentName: string(domain.AgentAccountProviderClaude), AccountID: &id}
	b, bound, err := l.rotationBinding.CurrentBinding(ctx, sess)
	if err != nil {
		return domain.FailoverResult{}, fmt.Errorf("companion failover binding: %w", err)
	}
	if !bound {
		return domain.FailoverResult{}, nil
	}
	return l.prepareBoundPoolFailover(ctx, b, sessionID, "", l.companionAccountPool(ctx, id), kind, trigger)
}

// companionAccountPool is the vendor pool of the account a companion is bound
// to, "" for Anthropic or an account that cannot be read. It only labels the
// rotation audit; the rotation engine reads the pool from the account itself.
func (l *Lifecycle) companionAccountPool(ctx context.Context, accountID string) string {
	if l.accountGetter == nil {
		return ""
	}
	acct, err := l.accountGetter(ctx, accountID)
	if err != nil || acct == nil {
		return ""
	}
	return acct.UpstreamName
}

func (l *Lifecycle) commitCompanionFailover(ctx context.Context, sessionID string, r domain.FailoverResult) error {
	if l.companionRegistrar == nil {
		return nil
	}
	l.companionRegistrar.RebindCompanion(sessionID, r.NextAccountID)
	l.recordRotationAudit(ctx, rotation.AuditEvent{SessionID: sessionID, Provider: string(domain.AgentAccountProviderClaude), Trigger: r.Trigger, FromAccount: l.resolveAccountLabel(ctx, r.FromAccountID), ToAccount: l.resolveAccountLabel(ctx, r.NextAccountID), Outcome: "ROTATION_OUTCOME_ROTATED", Detail: poolDetail(r.Pool, "failover proxy: Claude companion child process replayed with next account")})
	l.captureFailoverRotation(ctx, r)
	return nil
}

func (l *Lifecycle) prepareBoundProxyFailover(ctx context.Context, b RotationBinding, sessionID, chatID string, kind rotation.SignalKind, trigger string) (domain.FailoverResult, error) {
	return l.prepareBoundPoolFailover(ctx, b, sessionID, chatID, "", kind, trigger)
}

// prepareBoundPoolFailover is prepareBoundProxyFailover for a subagent pool's
// binding when pool is set: the result and any audit row it leaves name the pool.
func (l *Lifecycle) prepareBoundPoolFailover(ctx context.Context, b RotationBinding, sessionID, chatID, pool string, kind rotation.SignalKind, trigger string) (domain.FailoverResult, error) {
	cooldown := l.decideProxyCooldown(ctx, kind, b.CappedAccountID, sessionID, b.RotationCapable)
	outcome, err := l.rotationDecider(ctx, proxyRotationSignal(b, kind, cooldown))
	if err != nil {
		return domain.FailoverResult{}, fmt.Errorf("failover: decide: %w", err)
	}
	if outcome.Kind != rotation.OutcomeRotate || outcome.NextAccount == nil {
		l.recordNonRotateAudit(ctx, sessionID, chatID, b.Provider, trigger, b.CappedAccountID, pool, outcome, cooldown.SuppressCooldown)
		return domain.FailoverResult{}, nil
	}
	auth, err := l.accountMaterializer.UpstreamAuth(ctx, outcome.NextAccount)
	if err != nil {
		l.logger.Warn().Str("session", sessionID).Str("next_account_id", outcome.NextAccount.ID).Msg("failover proxy: materialize next account failed; passing original response through")
		return domain.FailoverResult{}, nil
	}
	if auth.IsZero() {
		return domain.FailoverResult{}, nil
	}
	return domain.FailoverResult{Rotate: true, Auth: auth, NextAccountID: outcome.NextAccount.ID, FromAccountID: b.CappedAccountID, Provider: b.Provider, Trigger: trigger, Pool: pool}, nil
}
