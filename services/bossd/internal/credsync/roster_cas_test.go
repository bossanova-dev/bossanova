package credsync

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"maps"
	"testing"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
)

// rosterRotationRace runs a competing peer rotation around this daemon's
// RollKey: before the CAS (the upload loses) or after it commits (the peer
// advances past it before the seal is read back).
type rosterRotationRace struct {
	Remote
	afterCommit bool
	races       int
	race        func(context.Context) error
}

func (r *rosterRotationRace) RollKey(ctx context.Context, expected, generation int64, seals []KeySeal, blobs []Blob) error {
	var err error
	if r.afterCommit {
		err = r.Remote.RollKey(ctx, expected, generation, seals, blobs)
	}
	if r.races > 0 {
		r.races--
		if raceErr := r.race(ctx); raceErr != nil {
			return raceErr
		}
	}
	if r.afterCommit {
		return err
	}
	return r.Remote.RollKey(ctx, expected, generation, seals, blobs)
}

func addRosterRevocation(t *testing.T, roster credentialRosterState, id string) {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	roster[string(pub)] = core.Device{CloudID: id, Active: false}
}

// staleRosterRace gives peer c a roster on which b is still active, so every
// generation c creates is sealed to b. It returns the race and b's latest key.
func staleRosterRace(t *testing.T, f *syncFixture, roster credentialRosterState, afterCommit bool) (*rosterRotationRace, *[]byte) {
	t.Helper()
	ctx := context.Background()
	peer := addRosterPeer(t, f, roster)
	f.cloud.rows = append(f.cloud.rows, AgentAccountMetadata{SyncedAgentAccountID: "fresh"})
	f.cloud.caller = "a"
	if err := f.a.Publish(ctx, "account", "original"); err != nil {
		t.Fatal(err)
	}
	f.cloud.caller = "c"
	if err := peer.Receive(ctx, "account"); err != nil {
		t.Fatal(err)
	}
	addRosterRevocation(t, roster, "d")
	stale := maps.Clone(roster)
	addRosterRevocation(t, stale, "e")
	peer.config.Roster = stale
	roster.revoke(f.cloud.devices[1].IdentityPublicKey)
	var sharedKey []byte
	race := &rosterRotationRace{Remote: f.cloud, afterCommit: afterCommit, races: 1, race: func(ctx context.Context) error {
		f.cloud.caller = "c"
		defer func() { f.cloud.caller = "a" }()
		if err := peer.EnsureCredentialKey(ctx); err != nil {
			return err
		}
		if err := peer.roll(ctx, "", f.cloud.devices); err != nil {
			return err
		}
		var seal signedKeySeal
		if err := json.Unmarshal(f.cloud.seals["b"], &seal); err != nil {
			return err
		}
		var err error
		sharedKey, err = OpenCredentialKey(f.privateB, seal.Box, "u", f.cloud.generation)
		return err
	}}
	f.a.remote = race
	f.la.rows["fresh"] = LocalCredential{LocalID: "fresh"}
	f.la.secrets["fresh"] = []byte("new local credential")
	f.cloud.caller = "a"
	return race, &sharedKey
}

func assertRevokedCannotRead(t *testing.T, f *syncFixture, id string, revokedKey []byte) {
	t.Helper()
	if len(revokedKey) == 0 {
		t.Fatal("competing peer did not give the revoked device an authentic key seal")
	}
	blob, ok := f.cloud.blobs[id]
	if !ok {
		t.Fatalf("credential %s was not published", id)
	}
	if _, err := DecryptCredential(revokedKey, blob.Ciphertext, f.a.aad(blob)); err == nil {
		t.Fatalf("credential %s was published under a key shared with a roster-revoked device", id)
	}
	if len(f.cloud.seals["b"]) != 0 {
		t.Fatal("roster-revoked device holds a seal for the published generation")
	}
}

func TestRosterRevocationWinsLostRotation_DeviceRoster_AC285203(t *testing.T) {
	for name, afterCommit := range map[string]bool{"CAS loss": false, "peer advances committed upload": true} {
		t.Run(name, func(t *testing.T) {
			f, roster := rosterSyncFixture(t)
			_, sharedKey := staleRosterRace(t, f, roster, afterCommit)
			if err := f.a.Publish(context.Background(), "fresh", "fresh"); err != nil {
				t.Fatalf("revocation must rotate past the competing generation: %v", err)
			}
			assertRevokedCannotRead(t, f, "fresh", *sharedKey)
		})
	}
}

func TestRosterRevocationFailsClosedWhileRotationsKeepLosing(t *testing.T) {
	ctx := context.Background()
	f, roster := rosterSyncFixture(t)
	race, sharedKey := staleRosterRace(t, f, roster, false)
	race.races = rosterRotationAttempts
	if err := f.a.Publish(ctx, "fresh", "fresh"); !errors.Is(err, ErrConflict) {
		t.Fatalf("publish must wait for a generation excluding the revoked device: %v", err)
	}
	if _, ok := f.cloud.blobs["fresh"]; ok {
		t.Fatal("publish uploaded a credential while every rotation lost")
	}
	if err := f.a.Publish(ctx, "fresh", "fresh"); err != nil {
		t.Fatal(err)
	}
	assertRevokedCannotRead(t, f, "fresh", *sharedKey)
}

func TestRosterRevocationKnownToEveryDaemonRotatesOnce(t *testing.T) {
	ctx := context.Background()
	f, roster := rosterSyncFixture(t)
	peer := addRosterPeer(t, f, roster)
	f.cloud.caller = "a"
	if err := f.a.Publish(ctx, "account", "original"); err != nil {
		t.Fatal(err)
	}
	addRosterRevocation(t, roster, "d")
	for range 3 {
		for id, engine := range map[string]*Engine{"a": f.a, "c": peer} {
			f.cloud.caller = id
			if err := engine.EnsureCredentialKey(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	if f.cloud.generation != 2 {
		t.Fatalf("a revocation every daemon knows rotated to generation %d, want 2", f.cloud.generation)
	}
}

func stripSealExclusions(t *testing.T, encoded []byte, tamper func(*signedKeySeal)) []byte {
	t.Helper()
	var seal signedKeySeal
	if err := json.Unmarshal(encoded, &seal); err != nil || len(seal.ExcludedIdentities) == 0 {
		t.Fatalf("seal does not attest an excluded identity: %v", err)
	}
	tamper(&seal)
	tampered, err := json.Marshal(seal)
	if err != nil {
		t.Fatal(err)
	}
	return tampered
}

var sealExclusionTampers = map[string]func(*signedKeySeal){
	"stripped":   func(s *signedKeySeal) { s.ExcludedIdentities = nil },
	"downgraded": func(s *signedKeySeal) { s.Version, s.ExcludedIdentities = keySealVersion, nil },
	"forged":     func(s *signedKeySeal) { s.ExcludedIdentities = append(s.ExcludedIdentities, []byte("forged")) },
}

func TestRosterExclusionTamperingInvalidatesSeal(t *testing.T) {
	for name, tamper := range sealExclusionTampers {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			f, roster := rosterSyncFixture(t)
			f.cloud.caller = "a"
			if err := f.a.Publish(ctx, "account", "original"); err != nil {
				t.Fatal(err)
			}
			roster.revoke(f.cloud.devices[1].IdentityPublicKey)
			if err := f.a.EnsureCredentialKey(ctx); err != nil || f.cloud.generation != 2 {
				t.Fatalf("revocation did not rotate: generation %d, %v", f.cloud.generation, err)
			}
			f.cloud.seals["a"] = stripSealExclusions(t, f.cloud.seals["a"], tamper)
			if err := f.a.EnsureCredentialKey(ctx); err == nil {
				t.Fatal("a seal whose exclusions storage altered still opened")
			}
		})
	}
}

func TestRosterLaggingPeerNeverResealsAttestedExclusion(t *testing.T) {
	for name, lagging := range map[string]func(credentialRosterState) CredentialRoster{
		"stale roster":      func(r credentialRosterState) CredentialRoster { return maps.Clone(r) },
		"unverified roster": func(credentialRosterState) CredentialRoster { return credentialRosterState(nil) },
	} {
		for _, stripped := range []bool{false, true} {
			t.Run(name+map[bool]string{true: ", exclusions stripped by storage"}[stripped], func(t *testing.T) {
				ctx := context.Background()
				f, roster := rosterSyncFixture(t)
				peer := addRosterPeer(t, f, roster)
				f.cloud.caller = "a"
				if err := f.a.Publish(ctx, "account", "original"); err != nil {
					t.Fatal(err)
				}
				peer.config.Roster = lagging(roster)
				roster.revoke(f.cloud.devices[1].IdentityPublicKey)
				if err := f.a.EnsureCredentialKey(ctx); err != nil || f.cloud.generation != 2 || len(f.cloud.seals["b"]) != 0 {
					t.Fatalf("revocation did not rotate away from b: generation %d, %v", f.cloud.generation, err)
				}
				f.cloud.caller = "c"
				if stripped {
					f.cloud.seals["c"] = stripSealExclusions(t, f.cloud.seals["c"], sealExclusionTampers["downgraded"])
				}
				if err := peer.Receive(ctx, "account"); (err != nil) != stripped {
					t.Fatalf("receive error = %v, want error %v", err, stripped)
				}
				if len(f.cloud.seals["b"]) != 0 {
					t.Fatal("a peer with a lagging roster resealed the generation to a device its signer excluded")
				}
			})
		}
	}
}
