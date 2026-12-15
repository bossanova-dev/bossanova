package deviceroster

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"strings"
	"testing"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/rs/zerolog"
)

// appendBrowserReset puts a reset signed by a new browser on the relay, as
// bosso would after an account owner reset from a fresh browser.
func appendBrowserReset(t *testing.T, relay *rosterRelay) (fingerprint string) {
	t.Helper()
	relay.mu.Lock()
	defer relay.mu.Unlock()
	key := rosterKey(0x42)
	pub := key.Public().(ed25519.PublicKey)
	id, err := core.DeviceID(pub)
	if err != nil {
		t.Fatal(err)
	}
	seal := bytes.Repeat([]byte{0x43}, core.SealingKeySize)
	last := relay.records[len(relay.records)-1]
	hash := core.EntryHash(last.Entry)
	rec, err := core.Sign(core.Entry{
		UserScope: "user", Seq: uint64(len(relay.records)), PrevHash: hash[:], Kind: core.KindReset,
		DeviceID: id, DeviceKind: core.DeviceKindBrowser, Label: "Browser after reset",
		SigningPub: pub, SealingPub: seal, CloudID: "vwr_reset", CreatedAt: 1765800000, Signer: id,
	}, key)
	if err != nil {
		t.Fatal(err)
	}
	relay.records = append(relay.records, rec)
	fp, err := core.Fingerprint(pub, seal)
	if err != nil {
		t.Fatal(err)
	}
	return fp
}

func TestPinnedDaemonReportsResetPending_DeviceRoster_AC302004(t *testing.T) {
	ctx := context.Background()
	relay := &rosterRelay{}
	store := &rosterMemoryStore{}
	daemon := newRosterTestService(t, rosterKey(1), relay, store)
	if err := daemon.Sync(ctx); err != nil || daemon.Status().State != Member {
		t.Fatalf("genesis sync: %v %+v", err, daemon.Status())
	}
	fp := appendBrowserReset(t, relay)
	appends := relay.appends

	for round := range 2 {
		if err := daemon.Sync(ctx); err != nil {
			t.Fatalf("sync %d: %v", round, err)
		}
		status := daemon.Status()
		if status.State != ResetPending || status.PendingReset == nil || status.PendingReset.Fingerprint != fp {
			t.Fatalf("sync %d status = %+v, want reset_pending with %s", round, status, fp)
		}
		if !strings.Contains(status.Reason, "boss devices trust-reset --fingerprint "+fp) || !strings.Contains(status.Reason, "2025-12-15") {
			t.Fatalf("reason = %q", status.Reason)
		}
		if store.snapshot.Head == nil || store.snapshot.Head.Seq != 0 || len(store.snapshot.Entries) != 1 {
			t.Fatalf("sync %d persisted head %+v with %d entries, want only the pre-reset prefix", round, store.snapshot.Head, len(store.snapshot.Entries))
		}
	}
	if relay.appends != appends {
		t.Fatal("daemon appended (auto-genesis) after a pending reset")
	}
	if err := daemon.SignAdd(ctx, rosterSubject()); !errors.Is(err, ErrNotMember) {
		t.Fatalf("SignAdd under a pending reset = %v, want ErrNotMember", err)
	}
	if daemon.HasOtherActiveDevice() {
		t.Fatal("pending reset device counted as active")
	}
	details, err := daemon.Devices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var pending int
	for _, d := range details.Devices {
		if d.Device.Active {
			t.Fatalf("device %s active under a pending reset", d.Device.ID)
		}
		if d.Device.Pending {
			pending++
		}
	}
	if pending != 1 {
		t.Fatalf("pending devices = %d, want 1", pending)
	}
}

func TestTrustResetNeedsTheFingerprint_DeviceRoster_AC302004(t *testing.T) {
	ctx := context.Background()
	relay := &rosterRelay{}
	store := &rosterMemoryStore{}
	trusted := 0
	daemon, err := New(Config{UserScope: "user", DaemonID: "daemon", IdentityKey: rosterKey(1), Remote: relay, Store: store, Logger: zerolog.Nop(), OnResetTrusted: func() { trusted++ }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := daemon.TrustReset(ctx, "AAAA-BBBB-CCCC-DDDD"); err == nil {
		t.Fatal("trust without a roster succeeded")
	}
	if err := daemon.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := daemon.TrustReset(ctx, "AAAA-BBBB-CCCC-DDDD"); !errors.Is(err, ErrNoPendingReset) {
		t.Fatalf("trust with no reset = %v, want ErrNoPendingReset", err)
	}
	fp := appendBrowserReset(t, relay)
	if err := daemon.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := daemon.TrustReset(ctx, "AAAA-BBBB-CCCC-DDDD"); !errors.Is(err, ErrResetFingerprintMismatch) {
		t.Fatalf("wrong fingerprint = %v, want ErrResetFingerprintMismatch", err)
	}
	if store.snapshot.Head.Seq != 0 || trusted != 0 {
		t.Fatalf("wrong fingerprint moved the pin to %d (trusted=%d)", store.snapshot.Head.Seq, trusted)
	}
	reset, err := daemon.TrustReset(ctx, " "+strings.ToLower(fp)+" ")
	if err != nil {
		t.Fatalf("TrustReset: %v", err)
	}
	if reset.Seq != 1 || reset.Pending {
		t.Fatalf("trusted reset = %+v", reset)
	}
	if store.snapshot.Head.Seq != 1 || trusted != 1 {
		t.Fatalf("pin after trust = %d (trusted=%d), want 1", store.snapshot.Head.Seq, trusted)
	}
	if err := daemon.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if status := daemon.Status(); status.State != NotMember || status.PendingReset != nil {
		t.Fatalf("status after trust = %+v, want not-member", status)
	}
}
