package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"testing"

	"connectrpc.com/connect"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"

	"github.com/recurser/bossd/api/upstream"
	"github.com/recurser/bossd/internal/contentkeys"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
)

type wiredRosterSnapshot struct{}

type recoveredContentKeyRoster struct{}

func (recoveredContentKeyRoster) Snapshot(context.Context) (contentkeys.Snapshot, error) {
	return contentkeys.Snapshot{Identity: contentkeys.Identity{Account: "recovered"}}, nil
}

func TestContentKeyRosterRetriesKeyringFailure(t *testing.T) {
	attempts := 0
	unavailable := errors.New("keyring temporarily unavailable")
	roster := &deferredContentKeyRoster{load: func() (contentkeys.Roster, error) {
		attempts++
		if attempts == 1 {
			return nil, unavailable
		}
		return recoveredContentKeyRoster{}, nil
	}}
	if _, err := roster.Snapshot(t.Context()); !errors.Is(err, unavailable) {
		t.Fatalf("keyring failure not propagated: %v", err)
	}
	for range 2 {
		snapshot, err := roster.Snapshot(t.Context())
		if err != nil || snapshot.Identity.Account != "recovered" {
			t.Fatalf("roster did not recover: %+v %v", snapshot, err)
		}
	}
	if attempts != 2 {
		t.Fatalf("successful identity was reloaded: %d attempts", attempts)
	}
}

type rosterKeyFailureClient struct {
	bossanovav1connect.OrchestratorServiceClient
	entries []*pb.DeviceRosterEntry
}

func (c *rosterKeyFailureClient) ListDaemonDeviceRoster(_ context.Context, req *connect.Request[pb.ListDaemonDeviceRosterRequest]) (*connect.Response[pb.ListDaemonDeviceRosterResponse], error) {
	response := &pb.ListDaemonDeviceRosterResponse{}
	if len(c.entries) > 0 {
		last := c.entries[len(c.entries)-1]
		response.Head = &pb.DeviceRosterHead{Seq: last.Seq, EntryHash: last.EntryHash}
		if req.Msg.SinceSeq < uint64(len(c.entries)) {
			response.Entries = c.entries[req.Msg.SinceSeq:]
		}
	}
	return connect.NewResponse(response), nil
}

func (c *rosterKeyFailureClient) AppendDaemonDeviceRosterEntry(_ context.Context, req *connect.Request[pb.AppendDaemonDeviceRosterEntryRequest]) (*connect.Response[pb.AppendDaemonDeviceRosterEntryResponse], error) {
	hash := core.EntryHash(req.Msg.Entry)
	c.entries = append(c.entries, &pb.DeviceRosterEntry{Seq: uint64(len(c.entries)), Entry: req.Msg.Entry, Signature: req.Msg.Signature, EntryHash: hash[:]})
	return connect.NewResponse(&pb.AppendDaemonDeviceRosterEntryResponse{}), nil
}

func TestWireDeviceRosterRetriesContentKeyFailure(t *testing.T) {
	store := &wiredEnrollmentSnapshot{}
	w := &daemonWiring{deviceRosterStore: func(string) deviceroster.Store { return store }}
	cfg := &upstream.Config{DaemonID: "daemon"}
	client := &rosterKeyFailureClient{}
	key, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	keyErr := errors.New("keyring temporarily unavailable")
	reader := w.wireDeviceRosterWithKeyLoader(cfg, client, func() string { return "token" }, nil, ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, 32)), func() deviceroster.Scope {
		return deviceroster.Scope{UserID: "user", AccountScope: "account"}
	}, func(string) (*ecdh.PrivateKey, error) { return key, keyErr })
	if w.deviceRoster == nil || reader == nil || w.commandSigningKeys().Roster == nil {
		t.Fatal("content key failure disabled roster services")
	}
	if err := w.deviceRoster.Sync(t.Context()); err == nil {
		t.Fatal("unavailable key allowed enrollment")
	}
	if len(client.entries) != 0 {
		t.Fatal("unavailable key published irreversible genesis")
	}
	keyErr = nil
	roster, _, err := w.deviceRoster.SyncVerifiedRoster(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	deviceID, err := core.DeviceID(ed25519.PublicKey(ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, 32))[ed25519.SeedSize:]))
	if err != nil {
		t.Fatal(err)
	}
	device, ok := roster.Active(deviceID)
	if !ok || !bytes.Equal(device.SealingPub, key.PublicKey().Bytes()) {
		t.Fatalf("recovered genesis sealing key: %+v", device)
	}
}

func (wiredRosterSnapshot) Get(context.Context) (domain.DeviceRosterSnapshot, error) {
	return domain.DeviceRosterSnapshot{}, errors.New("store intentionally unavailable")
}
func (wiredRosterSnapshot) Set(context.Context, domain.DeviceRosterSnapshot) error { return nil }

func TestWireDeviceRosterUsesRegisteredLocalUserIDAndScopedStore(t *testing.T) {
	w := &daemonWiring{}
	var scope string
	w.deviceRosterStore = func(value string) deviceroster.Store { scope = value; return wiredRosterSnapshot{} }
	cfg := &upstream.Config{DaemonID: "daemon", OrchestratorURL: "https://cloud.example"}
	owner := &rosterRegistrationOwner{}
	call := owner.intercept(func(context.Context, connect.AnyRequest) (connect.AnyResponse, error) {
		return connect.NewResponse(&pb.RegisterDaemonResponse{UserId: "local-user-id"}), nil
	})
	req := connect.NewRequest(&pb.RegisterDaemonRequest{})
	req.Header().Set("Authorization", "Bearer header."+base64.RawURLEncoding.EncodeToString([]byte(`{"iss":"issuer","sub":"login-subject"}`))+".signature")
	if _, err := call(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	reader := w.wireDeviceRoster(cfg, nil, func() string { return "token" }, nil, ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, 32)), owner.Get)
	if w.deviceRoster == nil || reader == nil {
		t.Fatal("roster not wired")
	}
	if err := w.deviceRoster.Sync(context.Background()); err == nil {
		t.Fatal("fixture should stop at unavailable store")
	}
	if scope != "https://cloud.example\x00issuer\x00login-subject" {
		t.Fatalf("roster not wired with isolated scope: %q", scope)
	}
	w = &daemonWiring{}
	_ = w.wireDeviceRoster(cfg, nil, func() string { return "token" }, nil, nil, nil)
	if w.deviceRoster != nil {
		t.Fatal("roster wired without authenticated scope or key")
	}
}

func TestRosterRegistrationCapturesOwnerAcrossReRegistration(t *testing.T) {
	owner := &rosterRegistrationOwner{}
	changes := 0
	owner.onRegistration = func(changed bool) {
		if changed {
			changes++
		}
	}
	for _, id := range []string{"local-user-id", "local-user-id", "different-user", ""} {
		call := owner.intercept(func(context.Context, connect.AnyRequest) (connect.AnyResponse, error) {
			return connect.NewResponse(&pb.RegisterDaemonResponse{SessionToken: "daemon-token", UserId: id}), nil
		})
		if _, err := call(context.Background(), connect.NewRequest(&pb.RegisterDaemonRequest{})); err != nil {
			t.Fatal(err)
		}
		if owner.Get().UserID != id {
			t.Fatalf("registered owner: %q", owner.Get())
		}
	}
	if changes != 3 {
		t.Fatalf("owner transitions: %d", changes)
	}
}

type wiredEnrollmentSnapshot struct{ snapshot domain.DeviceRosterSnapshot }

func (s *wiredEnrollmentSnapshot) Get(context.Context) (domain.DeviceRosterSnapshot, error) {
	return s.snapshot, nil
}
func (s *wiredEnrollmentSnapshot) Set(_ context.Context, value domain.DeviceRosterSnapshot) error {
	s.snapshot = value
	return nil
}
