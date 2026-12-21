package session

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/account"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/rotation"
)

// A Claude session or chat can run its no-model subagents on a pool of its own.
// Claude Code stamps such a subagent's requests with the model id in
// CLAUDE_CODE_SUBAGENT_MODEL; every other request (the main agent, explicit
// tiers, inherit, Explore, Plan, background calls) keeps the main agent's id.
// The binding lives on the session row and, for a chat that has its own, on the
// chat row; the proxy matches the id exactly and signs the request from the
// subagent account. See SubagentRoute.

// effectiveSubagentBinding is the binding a Claude launch of sess, or of chat
// when it is the one launching, runs with. A chat's own binding wins, as its own
// account does; a chat without one runs on its session's when both run Claude.
func effectiveSubagentBinding(sess *models.Session, chat *domain.AgentChat) models.SubagentBinding {
	if chat != nil {
		if proxyAgentName(chat.AgentName) != string(domain.AgentAccountProviderClaude) {
			return models.SubagentBinding{}
		}
		if own, ok := chat.OwnSubagentBinding(); ok {
			return own
		}
		if !sameAgentSessionChat(sess, chat) {
			return models.SubagentBinding{}
		}
	}
	if sess == nil || proxyAgentName(sess.AgentName) != string(domain.AgentAccountProviderClaude) {
		return models.SubagentBinding{}
	}
	return sess.SubagentBinding()
}

// EffectiveSubagentBinding is the binding a Claude launch of sess, or of chat
// when it is the one launching, runs with: the chat's own, else its session's.
func EffectiveSubagentBinding(sess *models.Session, chat *domain.AgentChat) models.SubagentBinding {
	return effectiveSubagentBinding(sess, chat)
}

// ApplySubagentEnv adds the subagent model marker to a Claude spawn env whose
// failover proxy overlay is already applied. The launch edge lifts the marker
// out of the env into the plugin request (domain.TakeSubagentModel), so the id
// reaches Claude through its settings file and the pool's key reaches nothing.
// A binding with no proxy in front of the spawn is a refusal, not a spawn that
// would send the pool's id to Anthropic.
func (l *Lifecycle) ApplySubagentEnv(sess *models.Session, chat *domain.AgentChat, base map[string]string) (map[string]string, error) {
	b := effectiveSubagentBinding(sess, chat)
	if !b.IsSet() {
		return base, nil
	}
	accountID := ""
	if sess != nil {
		accountID = boundAccountID(sess.AccountID)
	}
	if err := account.RefuseUnproxiedSubagent(accountID, string(domain.AgentAccountProviderClaude), b.Pool, base); err != nil {
		return nil, err
	}
	if b.Model == "" {
		return nil, fmt.Errorf("subagent pool %s has no model id recorded; set the subagent pool again", b.Pool)
	}
	env := maps.Clone(base)
	env[domain.SubagentModelEnvKey] = b.Model
	return env, nil
}

// subagentRef is the row a subagent binding lives on, with the ids the audit
// and the failover need.
type subagentRef struct {
	SessionID      string
	AgentSessionID string // "" for the session's own binding
	Binding        models.SubagentBinding
	OnChat         bool
}

// resolveSubagentRef reads the binding the target's subagent traffic follows.
// ok is false when the target's row is gone or runs no Claude agent. A bare
// session target reads the session; a chat target reads the chat, then its
// session.
func (l *Lifecycle) resolveSubagentRef(ctx context.Context, target string) (_ subagentRef, ok bool, _ error) {
	if agentSessionID, _, isChat := domain.ParseProxyChatTarget(target); isChat {
		if l.agentChats == nil {
			return subagentRef{}, false, nil
		}
		chat, err := l.agentChats.GetByAgentSessionID(ctx, agentSessionID)
		if err != nil || chat == nil {
			if err == nil || errors.Is(err, domain.ErrNotFound) {
				return subagentRef{}, false, nil
			}
			return subagentRef{}, false, fmt.Errorf("get chat %s: %w", agentSessionID, err)
		}
		var sess *models.Session
		if l.sessions != nil && chat.SessionID != "" {
			if sess, err = l.sessions.Get(ctx, chat.SessionID); err != nil && !errors.Is(err, domain.ErrNotFound) {
				return subagentRef{}, false, fmt.Errorf("get session %s for chat %s: %w", chat.SessionID, agentSessionID, err)
			}
		}
		_, own := chat.OwnSubagentBinding()
		return subagentRef{
			SessionID: chat.SessionID, AgentSessionID: agentSessionID,
			Binding: effectiveSubagentBinding(sess, chat), OnChat: own,
		}, true, nil
	}
	if l.sessions == nil {
		return subagentRef{}, false, nil
	}
	sess, err := l.sessions.Get(ctx, target)
	if err != nil || sess == nil {
		if err == nil || errors.Is(err, domain.ErrNotFound) {
			return subagentRef{}, false, nil
		}
		return subagentRef{}, false, fmt.Errorf("get session %s: %w", target, err)
	}
	return subagentRef{SessionID: sess.ID, Binding: effectiveSubagentBinding(sess, nil)}, true, nil
}

// SubagentRoute picks the proxy target a request is signed and failed over
// under: target itself for the main agent, or its subagent target when the
// request's model is exactly the id the target's subagent pool stamps. model is
// read only for a target that has a subagent pool, so the proxy never parses a
// body for the common session. A target with no subagent pool, an unknown
// model, and a companion target all stay on target. The returned error is a
// failed lookup; the proxy answers it without forwarding anything.
func (l *Lifecycle) SubagentRoute(ctx context.Context, target string, model func() string) (string, error) {
	if _, isCompanion := domain.ParseProxyCompanionTarget(target); isCompanion {
		return target, nil
	}
	ref, ok, err := l.resolveSubagentRef(ctx, target)
	if err != nil {
		return "", upstreamLookupError(err)
	}
	if !ok || !ref.Binding.IsSet() || ref.Binding.Model == "" || model() != ref.Binding.Model {
		return target, nil
	}
	return domain.ProxyTargetForSubagent(target), nil
}

// currentSubagentUpstream is CurrentUpstream for a subagent target: the
// credential of the account the target's subagent pool is bound to. An unbound
// pool is a definite absence, never a fall-through to the main agent's account.
func (l *Lifecycle) currentSubagentUpstream(ctx context.Context, target string) (domain.UpstreamAuth, error) {
	if l.accountMaterializer == nil || l.accountGetter == nil {
		return domain.UpstreamAuth{}, nil
	}
	ref, ok, err := l.resolveSubagentRef(ctx, target)
	if err != nil {
		return domain.UpstreamAuth{}, upstreamLookupError(fmt.Errorf("current bearer: %w", err))
	}
	if !ok || !ref.Binding.IsSet() || ref.Binding.AccountID == "" {
		return domain.UpstreamAuth{}, fmt.Errorf("current bearer: subagent pool of %s is unbound: %w", ref.SessionID, domain.ErrUpstreamAuthAbsent)
	}
	return l.currentBearerForPoolAccount(ctx, target, ref.Binding.AccountID, poolUpstreamName(ref.Binding.Pool))
}

// poolUpstreamName is the account row's upstream name for a pool: "" for Anthropic.
func poolUpstreamName(pool string) *string {
	name := pool
	if pool == models.AnthropicPool {
		name = ""
	}
	return &name
}

// prepareSubagentFailover is PrepareFailover for a subagent target. It reads
// the subagent account as the capped one, so the rotation engine moves it to
// another account of the same pool (samePool) and cools only the account that
// capped; the main agent's binding is never read or written.
func (l *Lifecycle) prepareSubagentFailover(ctx context.Context, target string, kind rotation.SignalKind, trigger string) (domain.FailoverResult, error) {
	if !l.failoverProxyEnabled() || l.rotationBinding == nil || l.rotationDecider == nil || l.accountMaterializer == nil {
		return domain.FailoverResult{}, nil
	}
	ref, ok, err := l.resolveSubagentRef(ctx, target)
	if err != nil {
		return domain.FailoverResult{}, fmt.Errorf("failover: subagent binding: %w", err)
	}
	if !ok || !ref.Binding.IsSet() || ref.Binding.AccountID == "" {
		return domain.FailoverResult{}, nil
	}
	accountID := ref.Binding.AccountID
	sess := &models.Session{ID: ref.SessionID, AgentName: string(domain.AgentAccountProviderClaude), AccountID: &accountID}
	b, bound, err := l.rotationBinding.CurrentBinding(ctx, sess)
	if err != nil {
		return domain.FailoverResult{}, fmt.Errorf("failover: subagent current binding: %w", err)
	}
	if !bound {
		return domain.FailoverResult{}, nil
	}
	return l.prepareBoundPoolFailover(ctx, b, ref.SessionID, ref.AgentSessionID, ref.Binding.Pool, kind, trigger)
}

// commitSubagentFailover persists the subagent account a replay succeeded on
// and audits the rotation under its pool. The write names the pool it expects,
// so it cannot undo a rebind to another pool that landed during the replay.
func (l *Lifecycle) commitSubagentFailover(ctx context.Context, target string, r domain.FailoverResult) error {
	if !r.Rotate {
		return nil
	}
	ref, ok, err := l.resolveSubagentRef(ctx, target)
	if err != nil {
		return fmt.Errorf("commit subagent failover: %w", err)
	}
	if !ok || !ref.Binding.IsSet() {
		return nil
	}
	pool := r.Pool
	if pool == "" {
		pool = ref.Binding.Pool
	}
	written, err := l.writeSubagentAccount(ctx, ref, pool, r.NextAccountID)
	if err != nil {
		return err
	}
	if !written {
		l.logger.Warn().Str("session", ref.SessionID).Str("pool", pool).
			Msg("failover proxy: subagent binding changed during the replay; leaving the new binding in place")
		// Not nil: the proxy remembers the replay's credential only when the commit
		// succeeds, and the replay's account belongs to the pool that was replaced.
		return fmt.Errorf("subagent pool %s was rebound during the replay: %w", pool, domain.ErrFailoverSuperseded)
	}
	l.recordRotationAudit(ctx, rotation.AuditEvent{
		SessionID: ref.SessionID, ChatID: ref.AgentSessionID, Provider: r.Provider, Trigger: r.Trigger,
		FromAccount: l.resolveAccountLabel(ctx, r.FromAccountID), ToAccount: l.resolveAccountLabel(ctx, r.NextAccountID),
		Outcome: "ROTATION_OUTCOME_ROTATED",
		Detail:  poolDetail(pool, "failover proxy: replayed with next account, no pane respawn"),
	})
	l.captureFailoverRotation(ctx, r)
	return nil
}

// writeSubagentAccount moves ref's binding to accountID on the row it lives on.
func (l *Lifecycle) writeSubagentAccount(ctx context.Context, ref subagentRef, pool, accountID string) (bool, error) {
	if ref.OnChat {
		store, ok := l.agentChats.(db.ChatSubagentStore)
		if !ok {
			return false, fmt.Errorf("commit subagent failover: chat store cannot record a subagent account")
		}
		return store.SetSubagentAgentAccountID(ctx, ref.AgentSessionID, pool, accountID)
	}
	store, ok := l.sessions.(db.SessionSubagentStore)
	if !ok {
		return false, fmt.Errorf("commit subagent failover: session store cannot record a subagent account")
	}
	return store.SetSubagentAgentAccountID(ctx, ref.SessionID, pool, accountID)
}

// poolDetail names the subagent pool in an audit detail; the main agent's
// events (pool "") keep their text. The rotation recorder reads the pool back
// from it to keep each pool's episodes apart.
func poolDetail(pool, detail string) string { return rotation.PoolDetail(pool, detail) }

// spawnSubagentBinding is the own subagent binding a spawn runs with: the
// resumed row's when it carries one, since the row is the durable authority,
// else the one the caller carries over from the chat this spawn replaces. Nil
// means the spawn inherits the session's. A binding that is set but empty is an
// own binding: its subagents run on the main pool whatever the session says.
func spawnSubagentBinding(resumed *domain.AgentChat, carried *models.SubagentBinding) *models.SubagentBinding {
	if own := resumed.SubagentForReplacement(); own != nil {
		return own
	}
	return carried
}

// synthesizeSpawnChat builds the agent_chats view a fresh respawn resolves its
// account env from before the row exists: the chat-bound account (when
// boundAccount) and the own subagent binding the spawn runs with (see
// spawnSubagentBinding). It is nil when the chat binds neither, so the
// session's own binding applies.
func synthesizeSpawnChat(sessionID, agentSessionID, agentName string, accountID *string, boundAccount bool, ownSubagent *models.SubagentBinding) *domain.AgentChat {
	if !boundAccount && ownSubagent == nil {
		return nil
	}
	chat := &domain.AgentChat{SessionID: sessionID, AgentSessionID: agentSessionID, AgentName: agentName}
	if boundAccount {
		chat.AccountID = accountID
	}
	if ownSubagent != nil {
		pool := ownSubagent.Pool
		chat.SubagentPool = &pool
		if ownSubagent.AccountID != "" {
			account := ownSubagent.AccountID
			chat.SubagentAccountID = &account
		}
		chat.SubagentModel = ownSubagent.Model
	}
	return chat
}
