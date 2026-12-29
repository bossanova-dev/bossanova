package contentkeys

import (
	"bytes"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	"github.com/recurser/bossalib/kit/vcs"
)

// SessionScopes is the routing metadata returned with a key roster snapshot.
type SessionScopes struct {
	UserID                 string
	PersonalOrganizationID string
	Repositories           map[string]string
	// Unresolved means some organization's repositories are unknown, so a
	// repository missing from Repositories may belong to it rather than to the
	// personal organization.
	Unresolved bool
}

// SessionScope binds a session's cloud routing identity to its content key scope.
type SessionScope struct {
	OrganizationID string
	OwnerUserID    string
	Scope          Scope
}

func (m *Manager) SessionScope(organizationID, origin string) (SessionScope, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s := m.sessions
	if organizationID == "" {
		if origin == "" || s.PersonalOrganizationID == "" {
			return SessionScope{}, false
		}
		organizationID = s.Repositories[vcs.CanonicalRepoURL(origin)]
		if organizationID == "" {
			if s.Unresolved {
				return SessionScope{}, false
			}
			organizationID = s.PersonalOrganizationID
		}
	}
	scope := Scope{Kind: contentkey.ScopeOrganization, ID: organizationID}
	if organizationID == s.PersonalOrganizationID {
		scope = Scope{Kind: contentkey.ScopeUser, ID: s.UserID}
	}
	return SessionScope{OrganizationID: organizationID, OwnerUserID: s.UserID, Scope: scope}, true
}

// PersonalScope is where a session goes whose repository has no origin. An
// organization claims a repository by its origin, so such a session can only be
// the owner's own, whether or not every organization's repositories are known.
func (m *Manager) PersonalScope() (SessionScope, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s := m.sessions
	if s.UserID == "" || s.PersonalOrganizationID == "" {
		return SessionScope{}, false
	}
	return SessionScope{OrganizationID: s.PersonalOrganizationID, OwnerUserID: s.UserID, Scope: Scope{Kind: contentkey.ScopeUser, ID: s.UserID}}, true
}

// UserScope returns the owning account's user key scope once synchronized.
func (m *Manager) UserScope() (Scope, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.sessions.UserID == "" {
		return Scope{}, false
	}
	return Scope{Kind: contentkey.ScopeUser, ID: m.sessions.UserID}, true
}

// UserSealingKey returns the current active user content key for the daemon's
// owning account, or legacy=true when a fresh check confirmed the user scope
// has never held a content key. When neither holds (stale check, unowned
// daemon, revoked recipient, or missing user scope), ok and legacy are both false.
func (m *Manager) UserSealingKey() (key []byte, ref contentkey.KeyRef, legacy, ok bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.freshLocked() || m.unownedLocked() || m.sessions.UserID == "" {
		return nil, contentkey.KeyRef{}, false, false
	}
	userScope := Scope{Kind: contentkey.ScopeUser, ID: m.sessions.UserID}
	keys := m.scopes[userScope]
	if keys.ready {
		return bytes.Clone(keys.keys[keys.latest]), contentkey.KeyRef{ScopeKind: userScope.Kind, ScopeID: userScope.ID, Version: keys.latest}, false, true
	}
	if !m.held[userScope] && keys.legacy {
		return nil, contentkey.KeyRef{}, true, false
	}
	return nil, contentkey.KeyRef{}, false, false
}

// OrganizationSealingKey returns the current active content key for
// organizationID, or legacy=true when a fresh check confirmed the organization
// has never held a content key. When neither holds (stale check, rotation due,
// revoked recipient, or unknown organization), ok and legacy are both false.
func (m *Manager) OrganizationSealingKey(organizationID string) (key []byte, ref contentkey.KeyRef, legacy, ok bool) {
	if organizationID == "" {
		return nil, contentkey.KeyRef{}, false, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.freshLocked() || m.unownedLocked() {
		return nil, contentkey.KeyRef{}, false, false
	}
	s := m.sessions
	if s.UserID == "" {
		return nil, contentkey.KeyRef{}, false, false
	}
	orgScope := Scope{Kind: contentkey.ScopeOrganization, ID: organizationID}
	userScope := Scope{Kind: contentkey.ScopeUser, ID: s.UserID}
	isVerifiedTeam := m.held[orgScope] || m.verifiedOrgs[organizationID] || m.scopes[orgScope].ready || m.scopes[orgScope].verifiedRoster

	scope := orgScope
	if !isVerifiedTeam && (organizationID == s.PersonalOrganizationID || (m.personalOrgID != "" && organizationID == m.personalOrgID)) {
		scope = userScope
	}
	keys := m.scopes[scope]
	if keys.ready {
		return bytes.Clone(keys.keys[keys.latest]), contentkey.KeyRef{ScopeKind: scope.Kind, ScopeID: scope.ID, Version: keys.latest}, false, true
	}
	if !m.held[scope] && keys.legacy {
		if scope == orgScope && !isVerifiedTeam && (m.held[userScope] || m.scopes[userScope].latest > 0) {
			return nil, contentkey.KeyRef{}, false, false
		}
		return nil, contentkey.KeyRef{}, true, false
	}
	return nil, contentkey.KeyRef{}, false, false
}

// HasKey remembers a scope even when a later roster drops access to its keys.
func (m *Manager) HasKey(scope Scope) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.held[scope]
}
func (m *Manager) HasKeys() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.held) > 0
}

// AllowsPlaintext distinguishes a confirmed keyless scope from a failed or pending lookup.
func (m *Manager) AllowsPlaintext(scope Scope) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.freshLocked() && !m.held[scope] && (m.scopes[scope].legacy || m.unownedLocked())
}

// AllowsUnscopedPlaintext reports a fresh check that found no owning account while no key was held.
func (m *Manager) AllowsUnscopedPlaintext() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.freshLocked() && m.unownedLocked()
}
func (m *Manager) freshLocked() bool {
	return !m.checked.IsZero() && m.cfg.Now().Sub(m.checked) <= RotationPollInterval+syncTimeout
}

// markCheckedLocked records a fresh decision and counts a reopening when the gate or a scope was closed.
func (m *Manager) markCheckedLocked(opened bool) {
	if opened || !m.freshLocked() {
		m.reopened++
	}
	m.checked = m.cfg.Now()
}

// Reopened counts decisions made after the egress gate was closed, so senders can refresh what they sent while closed.
func (m *Manager) Reopened() uint64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.reopened
}
func (m *Manager) unownedLocked() bool { return m.unowned && len(m.held) == 0 }
