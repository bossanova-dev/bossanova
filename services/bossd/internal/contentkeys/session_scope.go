package contentkeys

import (
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	"github.com/recurser/bossalib/kit/vcs"
)

// SessionScopes is the routing metadata returned with a key roster snapshot.
type SessionScopes struct {
	UserID                 string
	PersonalOrganizationID string
	Repositories           map[string]string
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
			organizationID = s.PersonalOrganizationID
		}
	}
	scope := Scope{Kind: contentkey.ScopeOrganization, ID: organizationID}
	if organizationID == s.PersonalOrganizationID {
		scope = Scope{Kind: contentkey.ScopeUser, ID: s.UserID}
	}
	return SessionScope{OrganizationID: organizationID, OwnerUserID: s.UserID, Scope: scope}, true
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
