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

func sealingTestService(t *testing.T, key ed25519.PrivateKey, relay Remote, sealing []byte) *Service {
	t.Helper()
	s, err := New(Config{UserScope: "user", DaemonID: "daemon", IdentityKey: key, SealingPublicKey: sealing, Remote: relay, Store: &rosterMemoryStore{}, Logger: zerolog.Nop()})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func ownDevice(t *testing.T, s *Service) core.Device {
	t.Helper()
	roster, _, err := s.SyncVerifiedRoster(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	own, ok := roster.Active(s.id)
	if !ok {
		t.Fatal("daemon is not an active roster member")
	}
	return own
}

func lastKind(t *testing.T, records []core.Record) core.EntryKind {
	t.Helper()
	entry, err := core.Decode(records[len(records)-1].Entry)
	if err != nil {
		t.Fatal(err)
	}
	return entry.Kind
}

// refusingRelay stands in for a bosso that does not know set_sealing: its
// shared-contract verification refuses the entry.
type refusingRelay struct {
	*rosterRelay
	refuse bool
}

func (r *refusingRelay) Append(ctx context.Context, rec core.Record, head *core.Head) error {
	if entry, err := core.Decode(rec.Entry); err == nil && entry.Kind == core.KindSetSealing && r.refuse {
		return errors.New("invalid_argument: device roster entry is invalid")
	}
	return r.rosterRelay.Append(ctx, rec, head)
}

func TestPreSealingRootDaemonPublishesItsSealingKey_DeviceRoster_AC301402(t *testing.T) {
	ctx := context.Background()
	relay := &rosterRelay{}
	key := rosterKey(1)
	if err := sealingTestService(t, key, relay, nil).Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if len(relay.records) != 1 {
		t.Fatalf("pre-sealing genesis wrote %d records", len(relay.records))
	}

	sealing := bytes.Repeat([]byte{0x42}, core.SealingKeySize)
	upgraded := sealingTestService(t, key, relay, sealing)
	if err := upgraded.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if len(relay.records) != 2 || lastKind(t, relay.records) != core.KindSetSealing {
		t.Fatalf("roster records after upgrade = %d, want genesis + set_sealing", len(relay.records))
	}
	own := ownDevice(t, upgraded)
	if !bytes.Equal(own.SealingPub, sealing) || own.AddedSeq != 0 {
		t.Fatalf("own device = (sealing %x, addedSeq %d), want published key at seq 0", own.SealingPub, own.AddedSeq)
	}

	if err := upgraded.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	restarted := sealingTestService(t, key, relay, sealing)
	if err := restarted.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if len(relay.records) != 2 {
		t.Fatalf("published the sealing key again: %d records", len(relay.records))
	}
}

func TestDaemonWithSealingKeyOnRosterAppendsNothing(t *testing.T) {
	ctx := context.Background()
	relay := &rosterRelay{}
	s := sealingTestService(t, rosterKey(1), relay, bytes.Repeat([]byte{0x42}, core.SealingKeySize))
	if err := s.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if len(relay.records) != 1 || lastKind(t, relay.records) != core.KindGenesis {
		t.Fatalf("records = %d, want only a genesis carrying the key", len(relay.records))
	}
}

func TestAddedPreSealingDaemonPublishesItsOwnSealingKey(t *testing.T) {
	ctx := context.Background()
	relay := &rosterRelay{}
	root := sealingTestService(t, rosterKey(1), relay, bytes.Repeat([]byte{0x41}, core.SealingKeySize))
	if err := root.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	peerKey := rosterKey(2)
	pub := peerKey.Public().(ed25519.PublicKey)
	id, _ := core.DeviceID(pub)
	if err := root.SignAdd(ctx, core.Device{ID: id, Kind: core.DeviceKindDaemon, SigningPub: pub, CloudID: "peer"}); err != nil {
		t.Fatal(err)
	}
	sealing := bytes.Repeat([]byte{0x43}, core.SealingKeySize)
	peer := sealingTestService(t, peerKey, relay, sealing)
	relay.conflictOnce = true
	if err := peer.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	own := ownDevice(t, peer)
	if !bytes.Equal(own.SealingPub, sealing) || own.AddedSeq != 1 {
		t.Fatalf("peer device = (sealing %x, addedSeq %d), want published key at seq 1", own.SealingPub, own.AddedSeq)
	}
	entry, err := core.Decode(relay.records[len(relay.records)-1].Entry)
	if err != nil || entry.Kind != core.KindSetSealing || entry.Signer != id || entry.DeviceID != id {
		t.Fatalf("last entry = %+v (%v), want a set_sealing the peer signed for itself", entry, err)
	}
}

func TestNonMemberDaemonDoesNotPublishSealingKey(t *testing.T) {
	ctx := context.Background()
	relay := &rosterRelay{}
	if err := sealingTestService(t, rosterKey(1), relay, nil).Sync(ctx); err != nil {
		t.Fatal(err)
	}
	outsider := sealingTestService(t, rosterKey(2), relay, bytes.Repeat([]byte{0x44}, core.SealingKeySize))
	if err := outsider.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if len(relay.records) != 1 {
		t.Fatalf("non-member appended %d records", len(relay.records)-1)
	}
}

func TestRefusedSealingPublishKeepsRosterAndRetries(t *testing.T) {
	ctx := context.Background()
	relay := &refusingRelay{rosterRelay: &rosterRelay{}, refuse: true}
	key := rosterKey(1)
	if err := sealingTestService(t, key, relay, nil).Sync(ctx); err != nil {
		t.Fatal(err)
	}
	sealing := bytes.Repeat([]byte{0x42}, core.SealingKeySize)
	upgraded := sealingTestService(t, key, relay, sealing)
	if err := upgraded.Sync(ctx); err != nil {
		t.Fatalf("refused publish failed the roster sync: %v", err)
	}
	if upgraded.Status().State != Member || len(relay.records) != 1 {
		t.Fatalf("refused publish changed state %q or roster length %d", upgraded.Status().State, len(relay.records))
	}
	relay.refuse = false
	if err := upgraded.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ownDevice(t, upgraded).SealingPub, sealing) {
		t.Fatal("daemon did not publish its sealing key once the relay accepted it")
	}
}
