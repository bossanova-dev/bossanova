package deviceroster

import (
	"bytes"
	"errors"
	"testing"
)

func TestVerifiedContentRosterNotifiesOnlyOnChange(t *testing.T) {
	relay := &rosterRelay{}
	service := newRosterTestService(t, rosterKey(1), relay, &rosterMemoryStore{})
	changes := 0
	service.cfg.OnChange = func() { changes++ }
	if _, _, err := service.SyncVerifiedRoster(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.SyncVerifiedRoster(t.Context()); err != nil {
		t.Fatal(err)
	}
	if changes != 1 {
		t.Fatalf("unchanged roster generated %d notifications", changes)
	}
	if err := service.SignAdd(t.Context(), rosterSubject()); err != nil {
		t.Fatal(err)
	}
	if changes != 2 {
		t.Fatalf("join generated %d notifications", changes)
	}
}

func TestDeviceJoinPublishesSealingKey(t *testing.T) {
	root, peer, _ := joinServices(t)
	sealingPublic := bytes.Repeat([]byte{7}, 32)
	peer.cfg.SealingPublicKey = sealingPublic
	req, err := peer.RequestJoin(t.Context(), "second machine")
	if err != nil {
		t.Fatal(err)
	}
	if err := root.ConfirmJoin(t.Context(), req.ID, req.Payload); err != nil {
		t.Fatal(err)
	}
	roster, _, err := peer.SyncVerifiedRoster(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	device, ok := roster.Active(peer.id)
	if !ok || !bytes.Equal(device.SealingPub, sealingPublic) {
		t.Fatalf("joined daemon sealing key: %+v", device)
	}
}

func TestDeviceJoinRetriesUnavailableSealingKey(t *testing.T) {
	root, peer, remote := joinServices(t)
	sealingPublic := bytes.Repeat([]byte{8}, 32)
	keyErr := errors.New("keyring temporarily unavailable")
	peer.cfg.ResolveSealingPublicKey = func() ([]byte, error) { return sealingPublic, keyErr }
	if _, err := peer.RequestJoin(t.Context(), "second machine"); !errors.Is(err, keyErr) {
		t.Fatalf("unavailable sealing key: %v", err)
	}
	if len(remote.requests) != 0 {
		t.Fatal("join published without sealing key")
	}
	keyErr = nil
	req, err := peer.RequestJoin(t.Context(), "second machine")
	if err != nil {
		t.Fatal(err)
	}
	if err := root.ConfirmJoin(t.Context(), req.ID, req.Payload); err != nil {
		t.Fatal(err)
	}
	roster, _, err := peer.SyncVerifiedRoster(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	device, ok := roster.Active(peer.id)
	if !ok || !bytes.Equal(device.SealingPub, sealingPublic) {
		t.Fatalf("recovered join sealing key: %+v", device)
	}
}
