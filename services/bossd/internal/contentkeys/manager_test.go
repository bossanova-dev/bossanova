package contentkeys

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/recurser/bossalib/kit/safego"
	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
)

type managerRoster struct {
	snapshot Snapshot
	err      error
}

func (r *managerRoster) Snapshot(context.Context) (Snapshot, error) { return r.snapshot, r.err }

type managerRemote struct {
	mu        sync.Mutex
	wraps     []contentkey.WrappedKey
	due       bool
	fail      error
	race      bool
	maxBatch  int
	publishes int
}

func (r *managerRemote) List(_ context.Context, s Scope, id string) ([]contentkey.WrappedKey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []contentkey.WrappedKey
	for _, w := range r.wraps {
		if w.Ref.ScopeKind == s.Kind && w.Ref.ScopeID == s.ID && w.RecipientDeviceID == id {
			out = append(out, w)
		}
	}
	return out, r.fail
}
func (r *managerRemote) Publish(_ context.Context, ws []contentkey.WrappedKey) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail != nil {
		return r.fail
	}
	r.publishes++
	if r.maxBatch > 0 && len(ws) > r.maxBatch {
		return errors.New("publish batch limit exceeded")
	}
	for _, w := range ws {
		for _, old := range r.wraps {
			if old.Ref == w.Ref && old.RecipientDeviceID == w.RecipientDeviceID && (!bytes.Equal(old.Box, w.Box) || !bytes.Equal(old.Signature, w.Signature)) {
				return ErrAlreadyExists
			}
		}
	}
	for _, w := range ws {
		exists := false
		for _, old := range r.wraps {
			if old.Ref == w.Ref && old.RecipientDeviceID == w.RecipientDeviceID {
				exists = true
			}
		}
		if !exists {
			r.wraps = append(r.wraps, w)
		}
	}
	if r.race {
		return ErrAlreadyExists
	}
	r.due = false
	return nil
}

func TestLargeRosterMintFailsWithoutPartialPublication(t *testing.T) {
	for _, kind := range []contentkey.ScopeKind{contentkey.ScopeUser, contentkey.ScopeOrganization} {
		t.Run(fmt.Sprint(kind), func(t *testing.T) {
			m, source, remote, seal := managerFixture(t)
			source.snapshot.Scopes[0].Scope.Kind = kind
			for i := range 511 {
				source.snapshot.Scopes[0].Devices = append(source.snapshot.Scopes[0].Devices, Device{
					ID: fmt.Sprintf("device-%03d", i), SealingKey: seal.PublicKey().Bytes(),
				})
			}
			remote.maxBatch = 512
			if err := m.Sync(t.Context()); err != nil {
				t.Fatal(err)
			}
			if len(remote.wraps) != 512 || remote.publishes != 1 {
				t.Fatalf("boundary mint not atomic: %d wraps, %d publishes", len(remote.wraps), remote.publishes)
			}
			source.snapshot.Scopes[0].Devices = append(source.snapshot.Scopes[0].Devices, Device{
				ID: "extra", SealingKey: seal.PublicKey().Bytes(),
			})
			key, err := contentkey.NewKey()
			if err != nil {
				t.Fatal(err)
			}
			if err := m.publishVersion(t.Context(), source.snapshot.Identity, source.snapshot.Scopes[0], 2, key); err == nil {
				t.Fatal("oversized mint succeeded")
			}
			if len(remote.wraps) != 512 || remote.publishes != 1 {
				t.Fatal("oversized mint partially published a version")
			}
			if kind == contentkey.ScopeOrganization {
				remote.due = true
				if err := m.Sync(t.Context()); err == nil {
					t.Fatal("oversized rotation succeeded")
				}
				if _, _, ok := m.SealingKey(source.snapshot.Scopes[0].Scope); ok {
					t.Fatal("failed rotation left sealing enabled")
				}
			}
		})
	}
}

func (r *managerRemote) Rotation(_ context.Context, id string) (Rotation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var latest uint32
	for _, w := range r.wraps {
		if w.Ref.ScopeID == id && w.Ref.Version > latest {
			latest = w.Ref.Version
		}
	}
	return Rotation{Latest: latest, Due: r.due}, r.fail
}
func managerFixture(t *testing.T) (*Manager, *managerRoster, *managerRemote, *ecdh.PrivateKey) {
	t.Helper()
	pub, sign, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	seal, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	roster := &managerRoster{snapshot: Snapshot{Identity: Identity{DeviceID: "self", SigningKey: sign, SealingKey: seal, Account: "account"}, Scopes: []ScopeRoster{{Scope: Scope{Kind: contentkey.ScopeUser, ID: "user"}, CanMint: true, Devices: []Device{{ID: "self", SigningKey: pub, SealingKey: seal.PublicKey().Bytes(), CanWrap: true}}}}}}
	remote := &managerRemote{}
	return New(Config{Roster: roster, Remote: remote}), roster, remote, seal
}
func TestMintsUserKeyAtRosterGenesis(t *testing.T) {
	m, r, remote, priv := managerFixture(t)
	other, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r.snapshot.Scopes[0].Devices = append(r.snapshot.Scopes[0].Devices, Device{ID: "other", SealingKey: other.PublicKey().Bytes()})
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	key, ref, ok := m.SealingKey(Scope{contentkey.ScopeUser, "user"})
	if !ok || ref.Version != 1 || len(key) != 32 {
		t.Fatalf("missing genesis key: %v %+v", ok, ref)
	}
	if len(remote.wraps) != 2 {
		t.Fatalf("wrap count %d", len(remote.wraps))
	}
	selfWraps, err := remote.List(t.Context(), r.snapshot.Scopes[0].Scope, "self")
	if err != nil || len(selfWraps) != 1 {
		t.Fatalf("self wrap missing: %d %v", len(selfWraps), err)
	}
	opened, err := contentkey.Unwrap(selfWraps[0], "self", priv, func(string, contentkey.KeyRef) (ed25519.PublicKey, error) {
		return r.snapshot.Scopes[0].Devices[0].SigningKey, nil
	})
	if err != nil || !bytes.Equal(opened, key) {
		t.Fatalf("self wrap: %v", err)
	}
	key[0] ^= 1
	again, _, _ := m.SealingKey(Scope{contentkey.ScopeUser, "user"})
	if bytes.Equal(again, key) {
		t.Fatal("key cache exposed mutable memory")
	}
}
func TestWrapsExistingVersionsToNewDevice(t *testing.T) {
	m, r, remote, _ := managerFixture(t)
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	scope := r.snapshot.Scopes[0]
	second, err := contentkey.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	w, err := contentkey.Wrap(second, contentkey.KeyRef{ScopeKind: scope.Scope.Kind, ScopeID: scope.Scope.ID, Version: 2}, "self", scope.Devices[0].SealingKey, "self", r.snapshot.Identity.SigningKey)
	if err != nil {
		t.Fatal(err)
	}
	remote.wraps = append(remote.wraps, w)
	newPriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r.snapshot.Scopes[0].Devices = append(r.snapshot.Scopes[0].Devices, Device{ID: "join", SealingKey: newPriv.PublicKey().Bytes()})
	remote.race = true
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	ws, err := remote.List(t.Context(), scope.Scope, "join")
	if err != nil || len(ws) != 2 {
		t.Fatalf("new device wraps %d: %v", len(ws), err)
	}
}
func TestRotatesOrgKeyExcludingRemovedMember(t *testing.T) {
	m, r, remote, _ := managerFixture(t)
	r.snapshot.Scopes[0].Scope = Scope{contentkey.ScopeOrganization, "org"}
	removed, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r.snapshot.Scopes[0].Devices = append(r.snapshot.Scopes[0].Devices, Device{ID: "removed", SealingKey: removed.PublicKey().Bytes()})
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	r.snapshot.Scopes[0].Devices = r.snapshot.Scopes[0].Devices[:1]
	remote.due = true
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, ref, ok := m.SealingKey(Scope{contentkey.ScopeOrganization, "org"})
	if !ok || ref.Version != 2 {
		t.Fatalf("rotation key %+v: %v", ref, ok)
	}
	for _, w := range remote.wraps {
		if w.Ref.Version == 2 && w.RecipientDeviceID == "removed" {
			t.Fatal("removed member received new key")
		}
	}
}
func TestRefusesWrapFromUnauthorizedSigner(t *testing.T) {
	m, r, remote, _ := managerFixture(t)
	_, bad, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := contentkey.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	w, err := contentkey.Wrap(key, contentkey.KeyRef{ScopeKind: contentkey.ScopeUser, ScopeID: "user", Version: 1}, "self", r.snapshot.Scopes[0].Devices[0].SealingKey, "evil", bad)
	if err != nil {
		t.Fatal(err)
	}
	remote.wraps = []contentkey.WrappedKey{w}
	if err := m.Sync(t.Context()); err == nil {
		t.Fatal("unauthorized wrap accepted")
	}
	if _, _, ok := m.SealingKey(Scope{contentkey.ScopeUser, "user"}); ok {
		t.Fatal("unauthorized key usable")
	}
}

func TestFailedUserScopeDoesNotBlockOrganizationRotation(t *testing.T) {
	m, r, remote, _ := managerFixture(t)
	user := r.snapshot.Scopes[0].Scope
	org := r.snapshot.Scopes[0]
	org.Scope = Scope{contentkey.ScopeOrganization, "org"}
	public, signing, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := contentkey.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	wrap, err := contentkey.Wrap(key, contentkey.KeyRef{ScopeKind: user.Kind, ScopeID: user.ID, Version: 1}, "self", r.snapshot.Scopes[0].Devices[0].SealingKey, "genesis", signing)
	if err != nil {
		t.Fatal(err)
	}
	remote.wraps = append(remote.wraps, wrap)
	r.snapshot.Scopes[0].Devices = append(r.snapshot.Scopes[0].Devices, Device{ID: "genesis", SigningKey: public, CanWrap: true})
	r.snapshot.Scopes[0].CanMint = false
	r.snapshot.Scopes = append(r.snapshot.Scopes, org)
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, userRef, _ := m.SealingKey(user)
	r.snapshot.Scopes[0].Devices = r.snapshot.Scopes[0].Devices[:1]
	r.snapshot.Scopes[0].Revoked = []string{"genesis"}
	for version := uint32(2); version <= 3; version++ {
		remote.due = true
		m.Invalidate()
		if err := m.Sync(t.Context()); err == nil {
			t.Fatal("invalid user wrap accepted")
		}
		if _, _, ok := m.SealingKey(user); ok {
			t.Fatal("failed user scope allowed sealing")
		}
		if _, ok := m.Key(userRef); !ok {
			t.Fatal("previously verified user key lost")
		}
		_, ref, ok := m.SealingKey(org.Scope)
		if !ok || ref.Version != version {
			t.Fatalf("independent rotation blocked: %+v %v", ref, ok)
		}
	}
}
func TestSealingGateFailsClosedWhileRotationDue(t *testing.T) {
	m, r, remote, _ := managerFixture(t)
	r.snapshot.Scopes[0].Scope = Scope{contentkey.ScopeOrganization, "org"}
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	r.snapshot.Scopes[0].CanMint = false
	remote.due = true
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := m.SealingKey(Scope{contentkey.ScopeOrganization, "org"}); ok {
		t.Fatal("rotation-due key usable")
	}
	remote.due = false
	remote.fail = errors.New("offline")
	if err := m.Sync(t.Context()); err == nil {
		t.Fatal("offline sync succeeded")
	}
	if _, _, ok := m.SealingKey(Scope{contentkey.ScopeOrganization, "org"}); ok {
		t.Fatal("offline key usable")
	}
}

func TestSealingKeyRevokedRecipients_TerminalEncryption_AC287101(t *testing.T) {
	m, r, remote, _ := managerFixture(t)
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	key, ref, ok := m.SealingKey(r.snapshot.Scopes[0].Scope)
	if !ok {
		t.Fatal("initial key unavailable")
	}
	r.snapshot.Scopes[0].Revoked = []string{"removed"}
	removed, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	w, err := contentkey.Wrap(key, ref, "removed", removed.PublicKey().Bytes(), "self", r.snapshot.Identity.SigningKey)
	if err != nil {
		t.Fatal(err)
	}
	remote.wraps = append(remote.wraps, w)
	r.snapshot.Scopes[0].CanMint = false
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := m.SealingKey(r.snapshot.Scopes[0].Scope); ok {
		t.Fatal("key covering revoked recipient usable")
	}
	r.snapshot.Scopes[0].CanMint = true
	if err := m.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, next, ok := m.SealingKey(r.snapshot.Scopes[0].Scope); !ok || next.Version != ref.Version+1 {
		t.Fatalf("removal did not rotate the user key: %+v %v", next, ok)
	}
	if _, ok := m.Key(ref); !ok {
		t.Fatal("rotation dropped the key older content needs")
	}
	if wraps, _ := remote.List(t.Context(), r.snapshot.Scopes[0].Scope, "removed"); len(wraps) != 1 {
		t.Fatalf("removed device holds %d versions, want only the old one", len(wraps))
	}
	m.Reset()
	if _, ok := m.Key(ref); ok {
		t.Fatal("account reset retained plaintext key")
	}
}

func TestContentKeyPollingAndShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, r, remote, _ := managerFixture(t)
		r.snapshot.Scopes[0].Scope = Scope{contentkey.ScopeOrganization, "org"}
		ctx, cancel := context.WithCancel(t.Context())
		done := safego.Go(zerolog.Nop(), func() { m.Run(ctx) })
		synctest.Wait()
		_, ref, ok := m.SealingKey(r.snapshot.Scopes[0].Scope)
		if !ok || ref.Version != 1 {
			t.Fatal("initial polling did not mint")
		}
		remote.mu.Lock()
		remote.due = true
		remote.mu.Unlock()
		time.Sleep(RotationPollInterval)
		synctest.Wait()
		_, ref, ok = m.SealingKey(r.snapshot.Scopes[0].Scope)
		if !ok || ref.Version != 2 {
			t.Fatal("scheduled polling did not rotate")
		}
		cancel()
		<-done
	})
}

func TestRotatesAfterPriorAdminSignerRemoved(t *testing.T) {
	for _, warm := range []bool{false, true} {
		name := "cold"
		if warm {
			name = "warm"
		}
		t.Run(name, func(t *testing.T) {
			m, r, remote, _ := managerFixture(t)
			scope := Scope{contentkey.ScopeOrganization, "org"}
			r.snapshot.Scopes[0].Scope = scope
			public, signing, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			key, err := contentkey.NewKey()
			if err != nil {
				t.Fatal(err)
			}
			ref := contentkey.KeyRef{ScopeKind: scope.Kind, ScopeID: scope.ID, Version: 1}
			w, err := contentkey.Wrap(key, ref, "self", r.snapshot.Scopes[0].Devices[0].SealingKey, "prior-admin", signing)
			if err != nil {
				t.Fatal(err)
			}
			remote.wraps = []contentkey.WrappedKey{w}
			r.snapshot.Scopes[0].Devices = append(r.snapshot.Scopes[0].Devices, Device{ID: "prior-admin", SigningKey: public, CanWrap: true})
			if warm {
				if err := m.Sync(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			r.snapshot.Scopes[0].Devices = r.snapshot.Scopes[0].Devices[:1]
			r.snapshot.Scopes[0].Revoked = []string{"prior-admin"}
			remote.due = true
			if err := m.Sync(t.Context()); err != nil {
				t.Fatalf("removed prior signer blocked fresh rotation: %v", err)
			}
			_, newRef, ok := m.SealingKey(scope)
			if !ok || newRef.Version != 2 {
				t.Fatalf("rotation unavailable: %+v %v", newRef, ok)
			}
			if warm {
				if old, ok := m.Key(ref); !ok || !bytes.Equal(old, key) {
					t.Fatal("previously verified historical key lost")
				}
			}
		})
	}
}
