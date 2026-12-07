package deviceroster

import (
	"context"
	"crypto/ed25519"
	"testing"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
)

func TestRecoveryAfterEveryDeviceRevoked_DeviceRoster_AC285501(t *testing.T) {
	ctx := context.Background()
	relay := &rosterRelay{}
	root := newRosterTestService(t, rosterKey(1), relay, &rosterMemoryStore{})
	recovery := rosterKey(5)
	if err := root.SetRecoveryKey(ctx, recovery.Public().(ed25519.PublicKey)); err != nil {
		t.Fatal(err)
	}
	if err := root.SignRevoke(ctx, root.id); err != nil {
		t.Fatal(err)
	}
	fresh := newRosterTestService(t, rosterKey(2), relay, &rosterMemoryStore{})
	fresh.cfg.DaemonID = "fresh-daemon"
	raw, err := fresh.PrepareRecoveryAdd(ctx, "replacement")
	if err != nil {
		t.Fatal(err)
	}
	rec := core.Record{Entry: raw, Signature: ed25519.Sign(recovery, raw)}
	if err := fresh.SubmitRecoveryAdd(ctx, rec); err != nil {
		t.Fatal(err)
	}
	if fresh.Status().State != Member {
		t.Fatal("recovered daemon is not an active member")
	}
	if err := fresh.SignAdd(ctx, rosterSubject()); err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.Get(ctx, rosterSubject().ID); err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryRotationAndSubmissionChecks_DeviceRoster_AC285502(t *testing.T) {
	ctx := context.Background()
	relay := &rosterRelay{}
	root := newRosterTestService(t, rosterKey(1), relay, &rosterMemoryStore{})
	old, replacement := rosterKey(5), rosterKey(6)
	if err := root.SetRecoveryKey(ctx, old.Public().(ed25519.PublicKey)); err != nil {
		t.Fatal(err)
	}
	fresh := newRosterTestService(t, rosterKey(2), relay, &rosterMemoryStore{})
	fresh.cfg.DaemonID = "fresh-daemon"
	stale, err := fresh.PrepareRecoveryAdd(ctx, "fresh")
	if err != nil {
		t.Fatal(err)
	}
	if err := root.SetRecoveryKey(ctx, replacement.Public().(ed25519.PublicKey)); err != nil {
		t.Fatal(err)
	}
	if err := fresh.SubmitRecoveryAdd(ctx, core.Record{Entry: stale, Signature: ed25519.Sign(old, stale)}); err == nil {
		t.Fatal("stale head accepted")
	}
	raw, err := fresh.PrepareRecoveryAdd(ctx, "fresh")
	if err != nil {
		t.Fatal(err)
	}
	if err := fresh.SubmitRecoveryAdd(ctx, core.Record{Entry: raw, Signature: ed25519.Sign(old, raw)}); err == nil {
		t.Fatal("old recovery key accepted")
	}
	entry, err := core.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	subject := rosterSubject()
	entry.DeviceID, entry.DeviceKind, entry.SigningPub, entry.SealingPub, entry.CloudID = subject.ID, subject.Kind, subject.SigningPub, subject.SealingPub, subject.CloudID
	other, err := core.Sign(entry, replacement)
	if err != nil {
		t.Fatal(err)
	}
	before := relay.appends
	if err := fresh.SubmitRecoveryAdd(ctx, other); err == nil {
		t.Fatal("recovery RPC added a different device")
	}
	if relay.appends != before {
		t.Fatal("invalid submission reached relay")
	}
	if err := fresh.SubmitRecoveryAdd(ctx, core.Record{Entry: raw, Signature: ed25519.Sign(replacement, raw)}); err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.PrepareRecoveryAdd(ctx, "again"); err == nil {
		t.Fatal("member prepared recovery")
	}
}
