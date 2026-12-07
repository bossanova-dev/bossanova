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
	r.snapshot.Sessions = SessionScopes{UserID: "user", PersonalOrganizationID: "personal", Repositories: map[string]string{"https://github.com/acme/repo": "org"}}
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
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
