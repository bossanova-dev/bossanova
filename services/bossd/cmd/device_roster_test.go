package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"

	"github.com/recurser/bossd/api/upstream"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
)

type wiredRosterSnapshot struct{}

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
	reader := w.wireDeviceRoster(cfg, nil, func() string { return "token" }, ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, 32)), owner.Get)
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
	_ = w.wireDeviceRoster(cfg, nil, func() string { return "token" }, nil, nil)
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
