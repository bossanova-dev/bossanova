package contentkeys

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
)

func TestSessionScopeRoutingAndHeldKey(t *testing.T) {
	m, r, _, _ := managerFixture(t)
	if _, ok := m.UserScope(); ok {
		t.Fatal("unsynchronized manager reported a user scope")
	}
	r.snapshot.Sessions = SessionScopes{UserID: "user", PersonalOrganizationID: "personal", Repositories: map[string]string{"https://github.com/acme/repo": "org"}}
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, ok := m.UserScope(); !ok || got != (Scope{Kind: contentkey.ScopeUser, ID: "user"}) {
		t.Fatalf("UserScope() = (%+v, %v), want user scope", got, ok)
	}
	for _, tc := range []struct {
		org, origin string
		want        Scope
		resolvedOrg string
	}{
		{"", "https://github.com/acme/repo.git", Scope{contentkey.ScopeOrganization, "org"}, "org"},
		{"", "https://github.com/other/repo", Scope{contentkey.ScopeUser, "user"}, "personal"},
		{"personal", "", Scope{contentkey.ScopeUser, "user"}, "personal"},
		{"org", "", Scope{contentkey.ScopeOrganization, "org"}, "org"},
	} {
		got, ok := m.SessionScope(tc.org, tc.origin)
		if !ok || got.Scope != tc.want || got.OrganizationID != tc.resolvedOrg || got.OwnerUserID != "user" {
			t.Fatalf("scope=%+v ok=%v", got, ok)
		}
	}
	if got, ok := m.PersonalScope(); !ok || got != (SessionScope{OrganizationID: "personal", OwnerUserID: "user", Scope: Scope{contentkey.ScopeUser, "user"}}) {
		t.Fatalf("PersonalScope() = (%+v, %v)", got, ok)
	}
	user := r.snapshot.Scopes[0].Scope
	if !m.HasKey(user) || !m.HasKeys() {
		t.Fatal("held key not remembered")
	}
	r.snapshot.Scopes = nil
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !m.HasKey(user) {
		t.Fatal("lost-access scope became legacy")
	}
	if _, _, ready := m.SealingKey(user); ready {
		t.Fatal("removed scope still seals")
	}
	m.Reset()
	if m.HasKeys() {
		t.Fatal("account reset retained scope")
	}
	if _, ok := m.UserScope(); ok {
		t.Fatal("account reset retained user scope")
	}
}

func TestPlaintextRequiresConfirmedKeylessScope(t *testing.T) {
	m, r, remote, _ := managerFixture(t)
	scope := r.snapshot.Scopes[0].Scope
	r.snapshot.Scopes[0].CanMint = false
	if m.AllowsPlaintext(scope) {
		t.Fatal("unknown scope allowed plaintext")
	}
	remote.fail = errors.New("offline")
	if m.Sync(t.Context()) == nil || m.AllowsPlaintext(scope) {
		t.Fatal("failed lookup allowed plaintext")
	}
	remote.fail = nil
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !m.AllowsPlaintext(scope) {
		t.Fatal("confirmed legacy scope refused plaintext")
	}
	m.Invalidate()
	if m.AllowsPlaintext(scope) {
		t.Fatal("invalidated scope allowed plaintext")
	}
	r.snapshot.Scopes[0].CanMint = true
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if m.AllowsPlaintext(scope) {
		t.Fatal("key-holding scope allowed plaintext")
	}
	m.Reset()
	if m.AllowsPlaintext(scope) {
		t.Fatal("reset allowed plaintext")
	}
}

func TestPlaintextWhileUnownedUntilKeyHeld(t *testing.T) {
	m, r, _, _ := managerFixture(t)
	scope := r.snapshot.Scopes[0].Scope
	r.err = fmt.Errorf("roster: %w", ErrUnowned)
	if m.Sync(t.Context()) == nil || !m.AllowsUnscopedPlaintext() || !m.AllowsPlaintext(scope) {
		t.Fatal("device without an owning account refused plaintext")
	}
	if _, ok := m.UserScope(); ok {
		t.Fatal("unowned device reported a user scope")
	}
	m.Invalidate()
	r.err = errors.New("offline")
	if m.Sync(t.Context()) == nil || m.AllowsUnscopedPlaintext() || m.AllowsPlaintext(scope) {
		t.Fatal("failed lookup allowed plaintext")
	}
	r.err = nil
	if err := m.Sync(t.Context()); err != nil || !m.HasKey(scope) {
		t.Fatalf("key not held: %v", err)
	}
	r.err = ErrUnowned
	if m.Sync(t.Context()) == nil || m.AllowsUnscopedPlaintext() || m.AllowsPlaintext(scope) {
		t.Fatal("device that held a key allowed plaintext after losing its account")
	}
	m.Reset()
	if m.AllowsUnscopedPlaintext() {
		t.Fatal("reset allowed plaintext before a check")
	}
	if m.Sync(t.Context()) == nil || !m.AllowsUnscopedPlaintext() {
		t.Fatal("reset device without an owning account refused plaintext")
	}
}

func TestEgressDecisionHoldsThroughSyncAndCountsReopening(t *testing.T) {
	m, r, _, _ := managerFixture(t)
	scope := r.snapshot.Scopes[0].Scope
	r.snapshot.Scopes[0].CanMint = false
	now := time.Now()
	m.cfg.Now = func() time.Time { return now }
	if err := m.Sync(t.Context()); err != nil || !m.AllowsPlaintext(scope) || m.Reopened() != 1 {
		t.Fatalf("first decision: %v reopened=%d", err, m.Reopened())
	}
	r.err = errors.New("offline")
	if m.Sync(t.Context()) == nil || !m.AllowsPlaintext(scope) {
		t.Fatal("failed sync discarded a fresh decision")
	}
	r.err = nil
	if err := m.Sync(t.Context()); err != nil || m.Reopened() != 1 {
		t.Fatalf("sync of an open gate counted a reopening: %v reopened=%d", err, m.Reopened())
	}
	now = now.Add(RotationPollInterval + syncTimeout + time.Second)
	if m.AllowsPlaintext(scope) {
		t.Fatal("stale decision allowed plaintext")
	}
	if err := m.Sync(t.Context()); err != nil || m.Reopened() != 2 {
		t.Fatalf("stale gate did not count its reopening: %v reopened=%d", err, m.Reopened())
	}
	m.Invalidate()
	if m.AllowsPlaintext(scope) {
		t.Fatal("invalidated decision allowed plaintext")
	}
	if err := m.Sync(t.Context()); err != nil || m.Reopened() != 3 {
		t.Fatalf("invalidated gate did not count its reopening: %v reopened=%d", err, m.Reopened())
	}
}

func TestOrganizationWithoutRosterIsKeylessUntilKeyed(t *testing.T) {
	m, r, remote, _ := managerFixture(t)
	org := Scope{Kind: contentkey.ScopeOrganization, ID: "org"}
	r.snapshot.Scopes = append(r.snapshot.Scopes, ScopeRoster{Scope: org})
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !m.AllowsPlaintext(org) {
		t.Fatal("organization with no roster and no key refused plaintext")
	}
	if _, _, ok := m.SealingKey(org); ok {
		t.Fatal("organization with no roster offered a sealing key")
	}
	remote.due = true
	m.Invalidate()
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if m.AllowsPlaintext(org) {
		t.Fatal("organization with a due rotation allowed plaintext")
	}
}

func TestFailedSyncDropsLegacyOnceKeyExists(t *testing.T) {
	m, r, remote, _ := managerFixture(t)
	org := Scope{Kind: contentkey.ScopeOrganization, ID: "org"}
	r.snapshot.Scopes = append(r.snapshot.Scopes, ScopeRoster{Scope: org})
	if err := m.Sync(t.Context()); err != nil || !m.AllowsPlaintext(org) {
		t.Fatalf("keyless organization refused plaintext: %v", err)
	}
	key, err := contentkey.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	other, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, signing, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	wrap, err := contentkey.Wrap(key, contentkey.KeyRef{ScopeKind: org.Kind, ScopeID: org.ID, Version: 1}, "self", other.PublicKey().Bytes(), "unauthorized", signing)
	if err != nil {
		t.Fatal(err)
	}
	remote.wraps = append(remote.wraps, wrap)
	if m.Sync(t.Context()) == nil {
		t.Fatal("unauthorized wrap accepted")
	}
	if m.AllowsPlaintext(org) {
		t.Fatal("failed sync kept plaintext for an organization that has a key")
	}
	remote.wraps = nil
	remote.fail = errors.New("offline")
	if m.Sync(t.Context()) == nil {
		t.Fatal("offline sync succeeded")
	}
	if m.AllowsPlaintext(org) {
		t.Fatal("offline sync restored plaintext")
	}
}

func TestOrganizationSealingKey(t *testing.T) {
	m, r, remote, _ := managerFixture(t)
	r.snapshot.Sessions = SessionScopes{UserID: "user", PersonalOrganizationID: "org-personal"}
	teamScope := Scope{Kind: contentkey.ScopeOrganization, ID: "org-legacy"}
	r.snapshot.Scopes = append(r.snapshot.Scopes, ScopeRoster{Scope: teamScope, VerifiedRoster: true})
	if key, _, legacy, ok := m.OrganizationSealingKey("org-personal"); ok || legacy || key != nil {
		t.Fatal("unchecked manager returned ready or legacy")
	}
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	key, ref, legacy, ok := m.OrganizationSealingKey("org-personal")
	if !ok || legacy || len(key) != contentkey.KeySize || ref.ScopeKind != contentkey.ScopeUser || ref.ScopeID != "user" {
		t.Fatalf("personal org sealing key = (%d, %+v, legacy=%v, ok=%v)", len(key), ref, legacy, ok)
	}
	if key, _, legacy, ok := m.OrganizationSealingKey("org-legacy"); ok || !legacy || key != nil {
		t.Fatalf("legacy team org = (%d, legacy=%v, ok=%v), want legacy", len(key), legacy, ok)
	}
	if key, _, legacy, ok := m.OrganizationSealingKey("org-unknown"); ok || legacy || key != nil {
		t.Fatalf("unknown org = (%d, legacy=%v, ok=%v), want closed", len(key), legacy, ok)
	}
	remote.due = true
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if key, _, legacy, ok := m.OrganizationSealingKey("org-legacy"); ok || legacy || key != nil {
		t.Fatalf("rotation-due team org = (%d, legacy=%v, ok=%v), want closed", len(key), legacy, ok)
	}
}

func TestOrganizationSealingKeyRefusesSpoofedClassificationAndUnowned(t *testing.T) {
	t.Run("unowned local daemon fails closed", func(t *testing.T) {
		m, r, _, _ := managerFixture(t)
		r.err = ErrUnowned
		_ = m.Sync(t.Context())
		if key, _, legacy, ok := m.OrganizationSealingKey("org-any"); ok || legacy || key != nil {
			t.Fatalf("unowned OrganizationSealingKey = (%d, legacy=%v, ok=%v), want closed", len(key), legacy, ok)
		}
	})

	t.Run("personal org spoofed as non-personal without verified team roster fails closed", func(t *testing.T) {
		m, r, _, _ := managerFixture(t)
		r.snapshot.Sessions = SessionScopes{UserID: "user"}
		r.snapshot.Scopes = append(r.snapshot.Scopes, ScopeRoster{
			Scope: Scope{Kind: contentkey.ScopeOrganization, ID: "org-personal"},
		})
		if err := m.Sync(t.Context()); err != nil {
			t.Fatal(err)
		}
		if key, _, legacy, ok := m.OrganizationSealingKey("org-personal"); ok || legacy || key != nil {
			t.Fatalf("spoofed non-personal org = (%d, legacy=%v, ok=%v), want closed", len(key), legacy, ok)
		}
	})

	t.Run("verified team org spoofed as personal while user scope is legacy fails closed", func(t *testing.T) {
		m, r, _, _ := managerFixture(t)
		teamScope := Scope{Kind: contentkey.ScopeOrganization, ID: "org-team"}
		r.snapshot.Scopes[0].CanMint = false
		r.snapshot.Scopes = append(r.snapshot.Scopes, ScopeRoster{
			Scope:          teamScope,
			Devices:        r.snapshot.Scopes[0].Devices,
			CanMint:        true,
			VerifiedRoster: true,
		})
		r.snapshot.Sessions = SessionScopes{UserID: "user"}
		if err := m.Sync(t.Context()); err != nil {
			t.Fatal(err)
		}
		if key, ref, legacy, ok := m.OrganizationSealingKey("org-team"); !ok || legacy || len(key) != contentkey.KeySize || ref.ScopeKind != contentkey.ScopeOrganization {
			t.Fatalf("initial team org = (%d, %+v, legacy=%v, ok=%v), want ready", len(key), ref, legacy, ok)
		}
		// Bosso now spoofs org-team as personal while dropping it from org scopes.
		r.snapshot.Scopes = r.snapshot.Scopes[:1]
		r.snapshot.Sessions = SessionScopes{UserID: "user", PersonalOrganizationID: "org-team"}
		if err := m.Sync(t.Context()); err != nil {
			t.Fatal(err)
		}
		if key, _, legacy, ok := m.OrganizationSealingKey("org-team"); ok || legacy || key != nil {
			t.Fatalf("spoofed personal team org = (%d, legacy=%v, ok=%v), want closed", len(key), legacy, ok)
		}
	})
}

type memoryHeld struct {
	scopes          map[string][]Scope
	readErr, setErr error
}

func (h *memoryHeld) HeldScopes(account string) ([]Scope, error) {
	return h.scopes[account], h.readErr
}

func (h *memoryHeld) MarkHeldScopes(account string, scopes []Scope) error {
	if h.setErr != nil {
		return h.setErr
	}
	h.scopes[account] = append(h.scopes[account], scopes...)
	return nil
}

func TestHeldTeamScopeSurvivesRestart(t *testing.T) {
	m, r, remote, _ := managerFixture(t)
	held := &memoryHeld{scopes: map[string][]Scope{}}
	m.cfg.Held = held
	team := Scope{Kind: contentkey.ScopeOrganization, ID: "org-team"}
	r.snapshot.Scopes = append(r.snapshot.Scopes, ScopeRoster{Scope: team, Devices: r.snapshot.Scopes[0].Devices, CanMint: true, VerifiedRoster: true})
	r.snapshot.Sessions = SessionScopes{UserID: "user"}
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, _, legacy, ok := m.OrganizationSealingKey(team.ID); !ok || legacy {
		t.Fatalf("keyed team org = (legacy=%v, ok=%v), want ready", legacy, ok)
	}
	// bossd restarts; bosso omits every wrap and reports the team org as never keyed to a member that cannot mint.
	r.snapshot.Scopes[1].CanMint = false
	remote.wraps = nil
	restarted := New(Config{Roster: r, Remote: remote, Held: held})
	if err := restarted.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if key, _, legacy, ok := restarted.OrganizationSealingKey(team.ID); ok || legacy || key != nil {
		t.Fatalf("held team org after restart = (%d, legacy=%v, ok=%v), want closed", len(key), legacy, ok)
	}
	if restarted.AllowsPlaintext(team) {
		t.Fatal("held team scope allowed plaintext after restart")
	}
}

func TestHeldStoreFailureFailsClosed(t *testing.T) {
	t.Run("unreadable", func(t *testing.T) {
		m, r, _, _ := managerFixture(t)
		m.cfg.Held = &memoryHeld{scopes: map[string][]Scope{}, readErr: errors.New("locked")}
		r.snapshot.Scopes = append(r.snapshot.Scopes, ScopeRoster{Scope: Scope{Kind: contentkey.ScopeOrganization, ID: "org-team"}, VerifiedRoster: true})
		r.snapshot.Sessions = SessionScopes{UserID: "user"}
		if m.Sync(t.Context()) == nil {
			t.Fatal("sync succeeded with unreadable held scopes")
		}
		if key, _, legacy, ok := m.OrganizationSealingKey("org-team"); ok || legacy || key != nil {
			t.Fatalf("unreadable held scopes = (%d, legacy=%v, ok=%v), want closed", len(key), legacy, ok)
		}
	})
	t.Run("unwritable", func(t *testing.T) {
		m, r, _, _ := managerFixture(t)
		m.cfg.Held = &memoryHeld{scopes: map[string][]Scope{}, setErr: errors.New("locked")}
		r.snapshot.Sessions = SessionScopes{UserID: "user", PersonalOrganizationID: "org-personal"}
		if m.Sync(t.Context()) == nil {
			t.Fatal("sync succeeded with unwritable held scopes")
		}
		if key, _, legacy, ok := m.OrganizationSealingKey("org-personal"); ok || legacy || key != nil {
			t.Fatalf("unwritable held scopes = (%d, legacy=%v, ok=%v), want closed", len(key), legacy, ok)
		}
	})
}

func TestUserSealingKey(t *testing.T) {
	m, r, _, _ := managerFixture(t)
	r.snapshot.Sessions = SessionScopes{UserID: "user", PersonalOrganizationID: "org-personal"}
	if key, _, legacy, ok := m.UserSealingKey(); ok || legacy || key != nil {
		t.Fatal("unchecked manager returned ready or legacy user key")
	}
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	key, ref, legacy, ok := m.UserSealingKey()
	if !ok || legacy || len(key) != contentkey.KeySize || ref.ScopeKind != contentkey.ScopeUser || ref.ScopeID != "user" || ref.Version != 1 {
		t.Fatalf("active UserSealingKey = (%d, %+v, legacy=%v, ok=%v)", len(key), ref, legacy, ok)
	}
	m.Invalidate()
	if key, _, legacy, ok := m.UserSealingKey(); ok || legacy || key != nil {
		t.Fatalf("invalidated UserSealingKey = (%d, legacy=%v, ok=%v), want closed", len(key), legacy, ok)
	}

	legacyM, legacyR, _, _ := managerFixture(t)
	legacyR.snapshot.Sessions = SessionScopes{UserID: "user"}
	legacyR.snapshot.Scopes[0].CanMint = false
	if err := legacyM.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if key, _, legacy, ok := legacyM.UserSealingKey(); ok || !legacy || key != nil {
		t.Fatalf("legacy UserSealingKey = (%d, legacy=%v, ok=%v), want legacy", len(key), legacy, ok)
	}

	unownedM, unownedR, _, _ := managerFixture(t)
	unownedR.err = ErrUnowned
	_ = unownedM.Sync(t.Context())
	if key, _, legacy, ok := unownedM.UserSealingKey(); ok || legacy || key != nil {
		t.Fatalf("unowned UserSealingKey = (%d, legacy=%v, ok=%v), want closed", len(key), legacy, ok)
	}
}

func TestOnKeysAvailableFiresOnlyWhenKeysOrUserGained(t *testing.T) {
	m, r, remote, _ := managerFixture(t)
	r.snapshot.Sessions = SessionScopes{UserID: "user"}
	r.snapshot.Scopes[0].CanMint = false
	calls := 0
	m.cfg.OnKeysAvailable = func() { calls++ }

	// First sync sets UserScope (UserID="user") with no keys yet -> fires once.
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("calls after initial user scope sync = %d, want 1", calls)
	}

	// Repeat sync with unchanged UserID and no new keys -> must not re-fire.
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("calls after unchanged repeat sync = %d, want 1", calls)
	}

	// Invalidate + re-sync with same state -> must not re-fire.
	m.Invalidate()
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("calls after invalidate with unchanged keys = %d, want 1", calls)
	}

	// Once a key version arrives for the user scope, OnKeysAvailable fires.
	r.snapshot.Scopes[0].CanMint = true
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("calls after minting v1 key = %d, want 2", calls)
	}

	// Another sync with the same v1 key -> must not re-fire.
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || len(remote.wraps) == 0 {
		t.Fatalf("calls after steady-state sync = %d (wraps=%d), want 2", calls, len(remote.wraps))
	}
}
