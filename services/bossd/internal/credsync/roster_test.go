package credsync

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossd/internal/devicekey"
)

type credentialRosterState map[string]core.Device

func (r credentialRosterState) CredentialDevices() (map[string]core.Device, error) { return r, nil }

func rosterSyncFixture(t *testing.T) (*syncFixture, credentialRosterState) {
	t.Helper()
	f := newSyncFixture(t)
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f.cloud.devices[1].IdentityPublicKey = pub
	f.b.config.IdentityKey = key
	f.a.trust.(*syncTrustCache).syncPins["b"] = pub
	f.b.trust.(*syncTrustCache).syncPins["b"] = pub
	r := credentialRosterState{string(f.cloud.devices[0].IdentityPublicKey): {CloudID: "a", Active: true}, string(pub): {CloudID: "b", Active: true}}
	f.a.config.Roster = r
	f.b.config.Roster = r
	return f, r
}

func TestRosterRecipientsAndRevocation_Accounts_AC285201(t *testing.T) {
	ctx := context.Background()
	f, r := rosterSyncFixture(t)
	f.cloud.caller = "a"
	if err := f.a.Publish(ctx, "account", "original"); err != nil {
		t.Fatal(err)
	}
	if len(f.cloud.seals["b"]) == 0 {
		t.Fatal("active enrolled roster peer received no seal")
	}
	r.revoke(f.cloud.devices[1].IdentityPublicKey)
	if err := f.a.EnsureCredentialKey(ctx); err != nil {
		t.Fatal(err)
	}
	if f.cloud.generation != 2 || len(f.cloud.seals["b"]) != 0 || len(f.cloud.seals["a"]) == 0 {
		t.Fatal("roster revocation did not rotate away from peer")
	}
	f.cloud.caller = "b"
	if err := f.b.Receive(ctx, "account"); err == nil {
		t.Fatal("roster-revoked daemon received new credentials")
	}
}

func TestRosterIgnoresUnsignedCloudRevocation_DeviceRoster_AC285204(t *testing.T) {
	ctx := context.Background()
	f, _ := rosterSyncFixture(t)
	f.cloud.caller = "a"
	if err := f.a.Publish(ctx, "account", "original"); err != nil {
		t.Fatal(err)
	}
	f.cloud.devices[1].Status = "revoked"
	if err := f.a.Roll(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	if f.cloud.generation != 1 || len(f.cloud.seals["b"]) == 0 {
		t.Fatal("unsigned cloud revocation changed roster authority")
	}
	f.cloud.caller = "b"
	if err := f.b.Receive(ctx, "account"); err != nil {
		t.Fatal(err)
	}
	if string(f.lb.secrets["received-account"]) != "oauth-secret" {
		t.Fatal("active roster peer lost credentials")
	}
}

func TestRosterExcludesUnknownOrUnverifiedRecipients(t *testing.T) {
	for _, missing := range []string{"roster", "enrollment"} {
		t.Run(missing, func(t *testing.T) {
			f, r := rosterSyncFixture(t)
			if missing == "roster" {
				delete(r, string(f.cloud.devices[1].IdentityPublicKey))
			} else {
				f.cloud.devices[1].ApprovalSignature[0] ^= 1
			}
			f.cloud.caller = "a"
			if err := f.a.EnsureCredentialKey(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(f.cloud.seals["b"]) != 0 {
				t.Fatal("recipient outside intersection received a seal")
			}
		})
	}
}

func TestRosterRefusesUnpinnedSubjectIdentity(t *testing.T) {
	ctx := context.Background()
	f, r := rosterSyncFixture(t)
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f.cloud.devices[1].IdentityPublicKey = pub
	r[string(pub)] = core.Device{CloudID: "substituted-device", Active: true}
	f.cloud.caller = "a"
	if err := f.a.EnsureCredentialKey(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.cloud.seals["b"]) != 0 {
		t.Fatal("server-substituted subject identity gained credentials")
	}
	devices, err := f.a.VerifiedDevices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || devices[0].DaemonID != "a" {
		t.Fatal("unconfirmed signing identity admitted for carry-over")
	}
}

func TestRosterPendingRotationDropsNewlyRevokedRecipient_DeviceRoster_AC285203(t *testing.T) {
	ctx := context.Background()
	f, r := rosterSyncFixture(t)
	f.cloud.caller = "a"
	if err := f.a.Publish(ctx, "account", "original"); err != nil {
		t.Fatal(err)
	}
	f.cloud.rollErrorBefore = true
	if err := f.a.roll(ctx, "absent", f.cloud.devices); err == nil {
		t.Fatal("fixture did not interrupt pending upload")
	}
	r.revoke(f.cloud.devices[1].IdentityPublicKey)
	if err := f.a.EnsureCredentialKey(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.cloud.seals["b"]) != 0 {
		t.Fatal("pending upload restored a roster-revoked recipient")
	}
}

type pendingRosterListFailure struct{ Remote }

func (pendingRosterListFailure) ListDevices(context.Context) ([]Device, error) {
	return nil, errors.New("device list unavailable")
}

func TestRosterAbsentRetainsPendingRotationUploadOrder(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	f.cloud.caller = "a"
	if err := f.a.Publish(ctx, "account", "original"); err != nil {
		t.Fatal(err)
	}
	f.cloud.rollErrorBefore = true
	if err := f.a.roll(ctx, "b", f.cloud.devices); err == nil {
		t.Fatal("fixture did not retain a pending rotation")
	}
	f.a.remote = pendingRosterListFailure{Remote: f.cloud}
	if err := f.a.EnsureCredentialKey(ctx); err == nil {
		t.Fatal("fixture should fail the post-upload device read")
	}
	if f.cloud.rolls != 1 {
		t.Fatal("pre-roster pending upload was blocked by an extra device-list request")
	}
}

func TestRosterRevocationRotatesWhenCloudOmitsRecipient(t *testing.T) {
	ctx := context.Background()
	f, r := rosterSyncFixture(t)
	f.cloud.caller = "a"
	if err := f.a.Publish(ctx, "account", "original"); err != nil {
		t.Fatal(err)
	}
	oldKey := append([]byte(nil), f.a.key...)
	r.revoke(f.cloud.devices[1].IdentityPublicKey)
	f.cloud.devices = f.cloud.devices[:1]
	if err := f.a.EnsureCredentialKey(ctx); err != nil {
		t.Fatal(err)
	}
	if f.cloud.generation != 2 || len(f.cloud.seals["b"]) != 0 {
		t.Fatal("omitted roster-revoked recipient retained the credential generation")
	}
	blob := f.cloud.blobs["account"]
	if _, err := DecryptCredential(oldKey, blob.Ciphertext, f.a.aad(blob)); err == nil {
		t.Fatal("revoked recipient's old key still decrypts credentials")
	}
	if err := f.a.EnsureCredentialKey(ctx); err != nil {
		t.Fatal(err)
	}
	if f.cloud.generation != 2 {
		t.Fatal("unchanged roster revocation rotated repeatedly")
	}
}

func TestRosterRevocationAfterLostRotationResponse(t *testing.T) {
	ctx := context.Background()
	f, r := rosterSyncFixture(t)
	f.cloud.caller = "a"
	if err := f.a.Publish(ctx, "account", "original"); err != nil {
		t.Fatal(err)
	}
	f.cloud.rollErrorAfter = true
	if err := f.a.roll(ctx, "absent", f.cloud.devices); err == nil {
		t.Fatal("fixture did not lose the committed rotation response")
	}
	f.cloud.caller = "b"
	if err := f.b.Receive(ctx, "account"); err != nil {
		t.Fatal(err)
	}
	r.revoke(f.cloud.devices[1].IdentityPublicKey)
	f.cloud.devices = f.cloud.devices[:1]
	f.cloud.caller = "a"
	if err := f.a.EnsureCredentialKey(ctx); err != nil {
		t.Fatal(err)
	}
	if f.cloud.generation != 3 || len(f.cloud.seals["b"]) != 0 {
		t.Fatal("lost response marked a shared generation safe after roster revocation")
	}
}

func addRosterPeer(t *testing.T, f *syncFixture, r credentialRosterState) *Engine {
	t.Helper()
	pub, identity, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signature, err := devicekey.SignApproval(f.signer, devicekey.Approval{ApproverDaemonID: "a", DaemonID: "c", DevicePub: key.PublicKey().Bytes()})
	if err != nil {
		t.Fatal(err)
	}
	f.cloud.devices = append(f.cloud.devices, Device{DaemonID: "c", Status: "enrolled", ApprovedByDaemonID: "a", DevicePublicKey: key.PublicKey().Bytes(), IdentityPublicKey: pub, ApprovalSignature: signature})
	r[string(pub)] = core.Device{CloudID: "c", Active: true}
	f.a.trust.(*syncTrustCache).syncPins["c"] = pub
	return NewEngine(Config{UserID: "u", DaemonID: "c", BootstrapDaemonID: "a", DeviceKey: key, IdentityKey: identity, Roster: r}, f.cloud,
		&syncLocal{rows: map[string]LocalCredential{}, secrets: map[string][]byte{}},
		&syncTrustCache{syncPins: syncPins{"a": f.cloud.devices[0].IdentityPublicKey, "b": f.cloud.devices[1].IdentityPublicKey, "c": pub}, records: map[string]Device{}, seals: map[int64][]byte{}})
}

func TestRosterSiblingRotatesWithoutPairwiseIdentityPin(t *testing.T) {
	ctx := context.Background()
	f, r := rosterSyncFixture(t)
	c := addRosterPeer(t, f, r)
	f.cloud.caller = "a"
	if err := f.a.Publish(ctx, "account", "original"); err != nil {
		t.Fatal(err)
	}
	for id, engine := range map[string]*Engine{"b": f.b, "c": c} {
		f.cloud.caller = id
		if err := engine.Receive(ctx, "account"); err != nil {
			t.Fatal(err)
		}
	}
	r.revoke(f.cloud.devices[0].IdentityPublicKey)
	f.cloud.caller = "b"
	if err := f.b.EnsureCredentialKey(ctx); err != nil {
		t.Fatal(err)
	}
	if f.cloud.generation != 2 || len(f.cloud.seals["c"]) == 0 {
		t.Fatal("valid roster sibling lost credential updates without a pairwise pin")
	}
	f.cloud.caller = "c"
	if err := c.Receive(ctx, "account"); err != nil {
		t.Fatal(err)
	}
}

func (r credentialRosterState) revoke(identity []byte) {
	member := r[string(identity)]
	member.Active = false
	r[string(identity)] = member
}

func TestRosterRejectsSubstitutedIdentityWithoutPairwisePin(t *testing.T) {
	f, _ := rosterSyncFixture(t)
	delete(f.a.trust.(*syncTrustCache).syncPins, "b")
	f.cloud.devices[1].IdentityPublicKey = f.cloud.devices[0].IdentityPublicKey
	f.cloud.caller = "a"
	if err := f.a.EnsureCredentialKey(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(f.cloud.seals["b"]) != 0 {
		t.Fatal("registry reassigned a trusted roster identity to a different daemon")
	}
}

func (r credentialRosterState) add(t *testing.T, cloudID string, kind core.DeviceKind, active bool) ed25519.PublicKey {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r[string(pub)] = core.Device{Kind: kind, CloudID: cloudID, SigningPub: pub, Active: active}
	return pub
}

type failingCredentialRoster struct{ err error }

func (r failingCredentialRoster) CredentialDevices() (map[string]core.Device, error) {
	return nil, r.err
}

func TestRosterPinsResolveOnlyActiveDaemonMembers(t *testing.T) {
	roster := credentialRosterState{}
	member := roster.add(t, "member", core.DeviceKindDaemon, true)
	roster.add(t, "revoked", core.DeviceKindDaemon, false)
	roster.add(t, "browser", core.DeviceKindBrowser, true)
	inconsistent := roster.add(t, "inconsistent", core.DeviceKindDaemon, true)
	roster[string(inconsistent)] = core.Device{Kind: core.DeviceKindDaemon, CloudID: "inconsistent", SigningPub: member, Active: true}
	roster.add(t, "twice", core.DeviceKindDaemon, true)
	roster.add(t, "twice", core.DeviceKindDaemon, true)
	localPin := make(ed25519.PublicKey, ed25519.PublicKeySize)
	pins := RosterPins(syncPins{"member": localPin, "local-only": localPin}.PinnedIdentity, roster)

	for _, id := range []string{"member", "local-only"} {
		if got, err := pins(id); err != nil || !bytes.Equal(got, localPin) {
			t.Fatalf("%s: local pin did not win: %x %v", id, got, err)
		}
	}
	if got, err := RosterPins(syncPins{}.PinnedIdentity, roster)("member"); err != nil || !bytes.Equal(got, member) {
		t.Fatalf("active roster daemon did not resolve: %x %v", got, err)
	}
	for _, id := range []string{"revoked", "browser", "inconsistent", "Member", "absent"} {
		if got, err := pins(id); !errors.Is(err, ErrNotFound) || got != nil {
			t.Fatalf("%s resolved to %x (%v)", id, got, err)
		}
	}
	if got, err := pins("twice"); err == nil || got != nil {
		t.Fatalf("ambiguous roster identity resolved to %x", got)
	}
	if got, err := RosterPins(syncPins{}.PinnedIdentity, credentialRosterState(nil))("member"); !errors.Is(err, ErrNotFound) || got != nil {
		t.Fatalf("unverified roster resolved %x (%v)", got, err)
	}
}

func TestRosterPinsFailClosed(t *testing.T) {
	rosterErr := errors.New("roster scope changed")
	if got, err := RosterPins(syncPins{}.PinnedIdentity, failingCredentialRoster{err: rosterErr})("member"); !errors.Is(err, rosterErr) || got != nil {
		t.Fatalf("roster read error resolved %x (%v)", got, err)
	}
	roster := credentialRosterState{}
	roster.add(t, "member", core.DeviceKindDaemon, true)
	keyringErr := errors.New("keyring locked")
	local := func(string) (ed25519.PublicKey, error) { return nil, keyringErr }
	if got, err := RosterPins(local, roster)("member"); !errors.Is(err, keyringErr) || got != nil {
		t.Fatalf("local pin read error fell through to the roster: %x (%v)", got, err)
	}
}

func TestRosterMemberVerifiesApprovalChainWithoutLocalPin(t *testing.T) {
	ctx := context.Background()
	f, r := rosterSyncFixture(t)
	f.cloud.caller = "a"
	if err := f.a.Publish(ctx, "account", "original"); err != nil {
		t.Fatal(err)
	}
	delete(f.b.trust.(*syncTrustCache).syncPins, "a")
	f.cloud.caller = "b"
	if err := f.b.Receive(ctx, "account"); err == nil {
		t.Fatal("approver trusted with neither a local pin nor a roster entry")
	}
	identity := ed25519.PublicKey(f.cloud.devices[0].IdentityPublicKey)
	r[string(identity)] = core.Device{Kind: core.DeviceKindDaemon, CloudID: "a", SigningPub: identity, Active: true}
	if err := f.b.Receive(ctx, "account"); err != nil {
		t.Fatal(err)
	}
	if string(f.lb.secrets["received-account"]) != "oauth-secret" {
		t.Fatal("roster member did not receive the shared credential")
	}
}
