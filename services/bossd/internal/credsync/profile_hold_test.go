package credsync

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"strings"
	"testing"

	"github.com/recurser/bossd/internal/devicekey"
)

// legacyRoll is the key roll of a bossd that predates profiles: it opens every
// account blob under the plain credential context and gives up on the first one
// it cannot open, exactly as Engine.roll did before the kind-bound context.
func legacyRoll(ctx context.Context, e *Engine, revokedID string) error {
	devices, err := e.remote.ListDevices(ctx)
	if err != nil {
		return err
	}
	devices, roster, err := e.rosterDevices(devices)
	if err != nil {
		return err
	}
	verified, err := e.recipients(devices, roster)
	if err != nil {
		return err
	}
	key, err := NewCredentialKey()
	if err != nil {
		return err
	}
	generation := e.generation + 1
	var survivors []Device
	for _, d := range verified {
		if d.DaemonID != revokedID {
			survivors = append(survivors, d)
		}
	}
	excluded, err := e.rosterExclusions(survivors)
	if err != nil {
		return err
	}
	seals, err := e.seals(key, generation, survivors, excluded)
	if err != nil {
		return err
	}
	rows, err := e.remote.ListAgentAccounts(ctx)
	if err != nil {
		return err
	}
	var blobs []Blob
	for _, row := range rows {
		blob, err := e.remote.GetBlob(ctx, row.SyncedAgentAccountID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		plain, err := DecryptCredential(e.key, blob.Ciphertext, legacyAAD(blob))
		if err != nil {
			return err
		}
		blob.KeyGeneration = generation
		blob.CredentialVersion++
		if blob.Ciphertext, err = EncryptCredential(key, plain, legacyAAD(blob)); err != nil {
			return err
		}
		blobs = append(blobs, blob)
	}
	return e.remote.RollKey(ctx, e.generation, generation, seals, blobs)
}

// legacyFleet is two current daemons (a, c) and one legacy daemon (b), with an
// OAuth account and a third-party profile account both in scope. Bosso reports
// only a and c as able to read profiles.
func legacyFleet(t *testing.T) *syncFixture {
	t.Helper()
	f := newSyncFixture(t)
	c, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := devicekey.SignApproval(f.signer, devicekey.Approval{ApproverDaemonID: "a", DaemonID: "c", DevicePub: c.PublicKey().Bytes()})
	if err != nil {
		t.Fatal(err)
	}
	f.cloud.devices = append(f.cloud.devices, Device{DaemonID: "c", Status: "enrolled", ApprovedByDaemonID: "a", DevicePublicKey: c.PublicKey().Bytes(), IdentityPublicKey: f.signer.Public().(ed25519.PublicKey), ApprovalSignature: sig})
	f.cloud.profileReaders = map[string]bool{"a": true, "c": true}
	f.cloud.rows = append(f.cloud.rows, AgentAccountMetadata{SyncedAgentAccountID: "profile", Provider: "claude", Label: "vendor", DesiredStatus: "enabled", IsInScope: true})
	f.la.rows["profile"] = LocalCredential{LocalID: "vendor-local"}
	f.la.secrets["vendor-local"] = bytes.Clone(profileTestBlob)
	f.cloud.caller = "a"
	if err := f.a.Publish(context.Background(), "account", "original"); err != nil {
		t.Fatal(err)
	}
	return f
}

func revoke(f *syncFixture, id string) {
	for i := range f.cloud.devices {
		if f.cloud.devices[i].DaemonID == id {
			f.cloud.devices[i].Status = "revoked"
		}
	}
}

// Before the hold, a profile published into a fleet with a legacy device made
// that device's own revocation roll fail on the first blob it could not open.
// This is the control for the test below.
func TestLegacyRollFailsOnceAProfileIsPublished_Accounts_AC301505(t *testing.T) {
	ctx := context.Background()
	f := legacyFleet(t)
	f.cloud.profileReaders["b"] = true // the unfixed engine had no reader check
	if err := f.a.Publish(ctx, "profile", "vendor-local"); err != nil {
		t.Fatal(err)
	}
	f.cloud.caller = "b"
	if err := f.b.EnsureCredentialKey(ctx); err != nil {
		t.Fatal(err)
	}
	revoke(f, "c")
	if err := legacyRoll(ctx, f.b, "c"); err == nil {
		t.Fatal("a legacy roll opened a profile blob; the control no longer reproduces the defect")
	}
}

func TestProfileStaysLocalWhileALegacyDeviceIsEnrolled_Accounts_AC301505(t *testing.T) {
	ctx := context.Background()
	f := legacyFleet(t)

	err := f.a.Publish(ctx, "profile", "vendor-local")
	var held *ProfileHeldError
	if !errors.Is(err, ErrProfileHeld) || !errors.As(err, &held) || len(held.Devices) != 1 || held.Devices[0] != "b" {
		t.Fatalf("Publish = %v, want the profile held for device b", err)
	}
	if !strings.Contains(err.Error(), "older boss") || strings.Contains(err.Error(), profileTestKey) {
		t.Fatalf("hold reason %q does not say what to fix, or leaks the key", err)
	}
	if _, ok := f.cloud.blobs["profile"]; ok {
		t.Fatal("the held profile reached bosso")
	}
	if !bytes.Equal(f.la.secrets["vendor-local"], profileTestBlob) {
		t.Fatal("the held profile is no longer usable on the daemon that added it")
	}
	if got := f.la.rows["profile"].SyncedCredentialVersion; got != 0 {
		t.Fatalf("a held profile was marked as published at version %d", got)
	}

	// Syncing everything else goes on, and the legacy daemon's own revocation
	// roll works because every blob it must open is one it can open.
	f.la.secrets["original"] = []byte("oauth-secret-2")
	if err := f.a.Publish(ctx, "account", "original"); err != nil {
		t.Fatalf("a held profile stopped the daemon's other accounts syncing: %v", err)
	}
	f.cloud.caller = "b"
	if err := f.b.EnsureCredentialKey(ctx); err != nil {
		t.Fatal(err)
	}
	revoke(f, "c")
	if err := legacyRoll(ctx, f.b, "c"); err != nil {
		t.Fatalf("the legacy daemon's roll failed: %v", err)
	}
	if f.cloud.generation != 2 {
		t.Fatalf("generation = %d, want the legacy roll's 2", f.cloud.generation)
	}
	f.cloud.caller = "a"
	f.la.secrets["original"] = []byte("oauth-secret-3")
	if err := f.a.Publish(ctx, "account", "original"); err != nil {
		t.Fatalf("a current daemon could not publish after the legacy roll: %v", err)
	}
}

// The profile needs no action from the user beyond what the reason says: it
// publishes by itself once the last device that could not read it is gone or
// has upgraded.
func TestHeldProfilePublishesOnceEveryDeviceCanReadIt_Accounts_AC301505(t *testing.T) {
	for name, fix := range map[string]func(*syncFixture){
		"the legacy device upgrades": func(f *syncFixture) { f.cloud.profileReaders["b"] = true },
		"the legacy device leaves":   func(f *syncFixture) { revoke(f, "b") },
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			f := legacyFleet(t)
			if err := f.a.Publish(ctx, "profile", "vendor-local"); !errors.Is(err, ErrProfileHeld) {
				t.Fatalf("Publish = %v, want the profile held", err)
			}
			fix(f)
			if err := f.a.Publish(ctx, "profile", "vendor-local"); err != nil {
				t.Fatalf("the profile did not publish once every device could read it: %v", err)
			}
			blob := f.cloud.blobs["profile"]
			if _, err := DecryptCredential(f.a.key, blob.Ciphertext, legacyAAD(blob)); err == nil {
				t.Fatal("the profile was published under the plain credential context")
			}
			if plain, err := f.a.open(blob); err != nil || !bytes.Equal(plain, profileTestBlob) {
				t.Fatalf("the published profile does not open: %v", err)
			}
			if f.la.rows["profile"].SyncedCredentialVersion != blob.CredentialVersion {
				t.Fatal("the publishing daemon did not record the published version")
			}
		})
	}
}

// A device list that flags no device readable, as an older bosso's does, is not
// evidence that a device is current: the profile stays local and says why.
func TestProfileIsHeldWhenReaderSupportIsUnknown_Accounts_AC301505(t *testing.T) {
	f := legacyFleet(t)
	f.cloud.profileReaders = nil
	if err := f.a.Publish(context.Background(), "profile", "vendor-local"); !errors.Is(err, ErrProfileHeld) {
		t.Fatalf("Publish = %v, want the profile held", err)
	}
	if _, ok := f.cloud.blobs["profile"]; ok {
		t.Fatal("a profile was published with no evidence its readers could open it")
	}
}

// A hostile roster label never reaches the terminal as control bytes.
func TestHeldProfileReasonCleansDeviceLabels_Accounts_AC301505(t *testing.T) {
	d := Device{DaemonID: "b\x1b[31m"}
	if got := deviceName(d, nil); got != "another device" {
		t.Fatalf("deviceName = %q, want a neutral name for an undisplayable daemon id", got)
	}
}

// The hold reason is what the account list shows: it names the blocking device
// and the fix, is recorded while the profile is held, and goes away once the
// profile publishes.
func TestHeldProfileRecordsAReasonUntilItPublishes_Accounts_AC301505(t *testing.T) {
	ctx := context.Background()
	f := legacyFleet(t)
	f.a.config.Holds = NewProfileHolds()

	if got := f.a.config.Holds.Reason("vendor-local"); got != "" {
		t.Fatalf("a profile never offered for publishing already has reason %q", got)
	}
	if err := f.a.Publish(ctx, "profile", "vendor-local"); !errors.Is(err, ErrProfileHeld) {
		t.Fatalf("Publish = %v, want the profile held", err)
	}
	want := "Not synced to your other machines: b is offline or runs an older Bossanova; it syncs once every machine is updated and online."
	if got := f.a.config.Holds.Reason("vendor-local"); got != want {
		t.Fatalf("hold reason = %q, want %q", got, want)
	}
	if got := f.a.config.Holds.Reason("original"); got != "" {
		t.Fatalf("another account carries the reason %q", got)
	}

	f.cloud.profileReaders["b"] = true
	if err := f.a.Publish(ctx, "profile", "vendor-local"); err != nil {
		t.Fatal(err)
	}
	if got := f.a.config.Holds.Reason("vendor-local"); got != "" {
		t.Fatalf("a published profile still reports %q", got)
	}
}

func TestProfileHeldReasonListsEveryBlockingDevice_Accounts_AC301505(t *testing.T) {
	got := (&ProfileHeldError{Devices: []string{"laptop", "desktop"}}).Reason()
	want := "Not synced to your other machines: laptop, desktop are offline or run an older Bossanova; it syncs once every machine is updated and online."
	if got != want {
		t.Fatalf("Reason = %q, want %q", got, want)
	}
}
