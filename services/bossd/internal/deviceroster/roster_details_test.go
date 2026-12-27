package deviceroster

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"testing"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/rs/zerolog"
)

func signedRosterRecord(t *testing.T, entry core.Entry, key ed25519.PrivateKey) core.Record {
	t.Helper()
	rec, err := core.Sign(entry, key)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func rosterFingerprint(t *testing.T, signing, sealing []byte) string {
	t.Helper()
	fp, err := core.Fingerprint(signing, sealing)
	if err != nil {
		t.Fatal(err)
	}
	return fp
}

// A relay that never held a genuine roster serves one founded by its own key, so its computer is
// an active row in the honest computer's list. The person compares with OwnFingerprint.
func TestOwnFingerprintIsNeverAServedRows_DeviceRoster_AC535904(t *testing.T) {
	rogue, honest := rosterKey(5), rosterKey(1)
	pub := func(key ed25519.PrivateKey) ed25519.PublicKey { return key.Public().(ed25519.PublicKey) }
	id := func(key ed25519.PrivateKey) string {
		v, err := core.DeviceID(pub(key))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	founder := signedRosterRecord(t, core.Entry{UserScope: "user", Kind: core.KindGenesis, DeviceID: id(rogue), DeviceKind: core.DeviceKindDaemon, Label: "macbook", SigningPub: pub(rogue), CloudID: "rogue", Signer: id(rogue), CreatedAt: 1}, rogue)
	prev := core.EntryHash(founder.Entry)
	added := signedRosterRecord(t, core.Entry{UserScope: "user", Seq: 1, PrevHash: prev[:], Kind: core.KindAdd, DeviceID: id(honest), DeviceKind: core.DeviceKindDaemon, SigningPub: pub(honest), CloudID: "daemon", Signer: id(rogue), CreatedAt: 2}, rogue)

	relay := &rosterRelay{records: []core.Record{founder, added}}
	details, err := newRosterTestService(t, honest, relay, &rosterMemoryStore{}).Devices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	isRogueListed := false
	for _, d := range details.Devices {
		isRogueListed = isRogueListed || d.Device.Active && d.Device.CloudID == "rogue"
	}
	if !isRogueListed {
		t.Fatal("the relay's computer is not in the list, so this proves nothing")
	}
	if want := rosterFingerprint(t, pub(honest), nil); details.OwnFingerprint != want {
		t.Fatalf("own fingerprint = %q, want %q from this daemon's key", details.OwnFingerprint, want)
	}
}

// What the computer prints has to equal what an honest roster makes another device show, with and
// without a published sealing key.
func TestOwnFingerprintEqualsTheHonestRow_DeviceRoster_AC535904(t *testing.T) {
	ctx := context.Background()
	sealing := bytes.Repeat([]byte{7}, core.SealingKeySize)
	for name, published := range map[string][]byte{"sealing key on the roster": sealing, "entry from before sealing keys": nil} {
		t.Run(name, func(t *testing.T) {
			key := rosterKey(1)
			s, err := New(Config{UserScope: "user", DaemonID: "daemon", IdentityKey: key, SealingPublicKey: published, Remote: &rosterRelay{}, Store: &rosterMemoryStore{}, Logger: zerolog.Nop()})
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Sync(ctx); err != nil {
				t.Fatal(err)
			}
			s.cfg.SealingPublicKey = sealing
			own, err := s.ownFingerprint(s.details().Devices)
			if err != nil {
				t.Fatal(err)
			}
			row := s.details().Devices[0].Device
			if want := rosterFingerprint(t, row.SigningPub, row.SealingPub); own != want {
				t.Fatalf("own fingerprint = %q, another device shows %q", own, want)
			}
		})
	}
}

func TestOwnFingerprintIsBlankWhenAKeyCannotBeRead_DeviceRoster_AC535904(t *testing.T) {
	s, err := New(Config{UserScope: "user", DaemonID: "daemon", IdentityKey: rosterKey(1), ResolveSealingPublicKey: func() ([]byte, error) { return nil, errors.New("keyring locked") }, Remote: &rosterRelay{}, Store: &rosterMemoryStore{}, Logger: zerolog.Nop()})
	if err != nil {
		t.Fatal(err)
	}
	if fp, err := s.ownFingerprint(nil); err == nil || fp != "" {
		t.Fatalf("own fingerprint = %q, %v; want none and why", fp, err)
	}
}
