package session

import (
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

// chatProxyAccountID is the account a chat-scoped proxy target carries as its
// fallback: the chat's own, else the account of the spawn view, which is the
// session's for a chat that owns only a subagent pool.
func chatProxyAccountID(spawnSess *models.Session, chat *domain.AgentChat) string {
	if chat.AccountID != nil {
		return *chat.AccountID
	}
	if spawnSess == nil {
		return ""
	}
	return boundAccountID(spawnSess.AccountID)
}

// retargetChatProxyToken moves the chat-scoped failover-proxy token that the
// spawn env was built with onto the agent session id the chat row now carries.
//
// It closes the one gap chat-scoped proxy targets open on a resume that REKEYS
// the row (BOS-1135). The env is materialized before the replacement run
// exists, so resolveAccountEnvForChat can only key the token on the chat's
// CURRENT (prior) id; the replacement process then bakes that URL into its
// environment permanently. Once syncResumedPrimaryChat moves the row to the new
// id, the frozen URL resolves to a target no row answers to: chatProxyBinding
// returns not-found, currentBearerForChat returns no bearer, and the proxy
// forwards the sentinel API key, which upstream rejects. Re-pointing the SAME
// token — rather than minting a second one the running process could never
// learn — is what keeps the resumed run authenticated.
//
// Call it only AFTER the rekey has been persisted: until then the prior id is
// still the correct target, so the ordering leaves no window in which neither
// id resolves. Guarded on the same discriminator resolveAccountEnvForChat uses,
// so a spawn that never took the chat-scoped branch never retargets; the
// registrar is a no-op for an unregistered chat either way.
//
// priorAgentSessionID is taken from the caller rather than read back off chat.
// The chat is only the binding authority here: by the time this runs the rekey
// has already happened, and a store that hands out a pointer into its own row
// (the in-memory test store does) would have mutated chat.AgentSessionID to the
// new id underneath us — silently turning the retarget into a no-op against
// exactly the store shape the test uses to prove it.
func (l *Lifecycle) retargetChatProxyToken(spawnSess *models.Session, chat *domain.AgentChat, priorAgentSessionID, newAgentSessionID string) {
	if l.proxyRegistrar == nil || spawnSess == nil || chat == nil || !chat.OwnsProxyTarget() {
		return
	}
	if spawnSess.ID == "" || priorAgentSessionID == "" || newAgentSessionID == "" ||
		priorAgentSessionID == newAgentSessionID {
		return
	}
	l.proxyRegistrar.RetargetChatToken(spawnSess.ID, priorAgentSessionID, newAgentSessionID, chatProxyAccountID(spawnSess, chat))
}
