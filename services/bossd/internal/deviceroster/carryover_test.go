package deviceroster

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"testing"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
)

func TestCarryOverLocalTrust_DeviceRoster_AC285201_AC285202(t *testing.T) {
	ctx := context.Background()
	relay := &rosterRelay{}
	root := newRosterTestService(t, rosterKey(1), relay, &rosterMemoryStore{})
	peerKey := rosterKey(2)
	peerPub := peerKey.Public().(ed25519.PublicKey)
	peerID, _ := core.DeviceID(peerPub)
	browser := rosterSubject()
	legacyPub := bytes.Repeat([]byte{8}, 32)
	legacyID, _ := core.LegacyDeviceID(legacyPub)
	legacy := core.Device{ID: legacyID, Kind: core.DeviceKindBrowser, SealingPub: legacyPub, CloudID: "old-browser"}
	daemon := core.Device{ID: peerID, Kind: core.DeviceKindDaemon, SigningPub: peerPub, CloudID: "peer"}
	root.cfg.CarryOver = func(context.Context) ([]core.Device, error) { return []core.Device{daemon, browser, legacy}, nil }
	if err := root.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	peer := newRosterTestService(t, peerKey, relay, &rosterMemoryStore{})
	peer.cfg.CarryOver = root.cfg.CarryOver
	if err := peer.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if len(relay.records) != 4 {
		t.Fatalf("entries=%d, want genesis and three carried devices", len(relay.records))
	}
	for _, s := range []*Service{root, peer} {
		for _, d := range []core.Device{browser, legacy} {
			a, err := s.Get(ctx, d.CloudID)
			if err != nil || !bytes.Equal(a.PublicKey, d.SealingPub) {
				t.Fatalf("carried approval=%v err=%v", a, err)
			}
		}
	}
	if _, err := peer.SigningKey(ctx, legacy.CloudID); err == nil {
		t.Fatal("legacy browser gained signing authority")
	}
	if err := root.SignRevoke(ctx, browser.ID); err != nil {
		t.Fatal(err)
	}
	if err := peer.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if len(relay.records) != 5 {
		t.Fatal("revoked device was re-added")
	}
	replacement := browser
	replacement.SigningPub = rosterKey(11).Public().(ed25519.PublicKey)
	replacement.ID, _ = core.DeviceID(replacement.SigningPub)
	peer.cfg.CarryOver = func(context.Context) ([]core.Device, error) { return []core.Device{replacement}, nil }
	if err := peer.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if len(relay.records) != 5 {
		t.Fatal("revoked cloud ID was re-added under another key")
	}

}

func TestCarryOverWaitsForMembership(t *testing.T) {
	ctx := context.Background()
	relay := &rosterRelay{}
	root := newRosterTestService(t, rosterKey(1), relay, &rosterMemoryStore{})
	if err := root.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	other := newRosterTestService(t, rosterKey(2), relay, &rosterMemoryStore{})
	calls := 0
	other.cfg.CarryOver = func(context.Context) ([]core.Device, error) { calls++; return []core.Device{rosterSubject()}, nil }
	if err := other.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatal("non-member read local migration evidence")
	}
	pub := rosterKey(2).Public().(ed25519.PublicKey)
	id, _ := core.DeviceID(pub)
	if err := root.SignAdd(ctx, core.Device{ID: id, Kind: core.DeviceKindDaemon, SigningPub: pub, CloudID: "other"}); err != nil {
		t.Fatal(err)
	}
	relay.conflictOnce = true
	if err := other.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Get(ctx, rosterSubject().ID); err == nil {
		t.Fatal("root has not synced new browser yet")
	}
	if err := root.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Get(ctx, rosterSubject().CloudID); err != nil {
		t.Fatal(err)
	}
}

type carryOverCompetingRelay struct {
	*rosterRelay
	beforeAppend func()
}

func (r *carryOverCompetingRelay) Append(ctx context.Context, rec core.Record, head *core.Head) error {
	if r.beforeAppend != nil {
		f := r.beforeAppend
		r.beforeAppend = nil
		f()
	}
	return r.rosterRelay.Append(ctx, rec, head)
}
func TestCarryOverRecomputesAfterPeerAppend(t *testing.T) {
	ctx := context.Background()
	relay := &carryOverCompetingRelay{rosterRelay: &rosterRelay{}}
	root := newRosterTestService(t, rosterKey(1), relay, &rosterMemoryStore{})
	if err := root.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	pub := rosterKey(2).Public().(ed25519.PublicKey)
	id, _ := core.DeviceID(pub)
	if err := root.SignAdd(ctx, core.Device{ID: id, Kind: core.DeviceKindDaemon, SigningPub: pub, CloudID: "peer"}); err != nil {
		t.Fatal(err)
	}
	peer := newRosterTestService(t, rosterKey(2), relay, &rosterMemoryStore{})
	source := func(context.Context) ([]core.Device, error) { return []core.Device{rosterSubject()}, nil }
	root.cfg.CarryOver = source
	peer.cfg.CarryOver = source
	relay.beforeAppend = func() {
		if err := peer.Sync(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err := root.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if len(relay.records) != 3 {
		t.Fatalf("duplicate browser records: %d", len(relay.records))
	}
}
