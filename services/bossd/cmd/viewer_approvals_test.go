package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	server "github.com/recurser/bossd/api/daemon"
	"github.com/recurser/bossd/internal/adapter/migrate"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/migrations"
)

func TestViewerApprovalWiring(t *testing.T) {
	database, err := db.OpenInMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := migrate.Run(database, migrations.FS); err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	key[0] = 7
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer daemon-token" {
			t.Error("missing daemon bearer")
		}
		w.Header().Set("Content-Type", "application/json")
		if _, err := fmt.Fprintf(w, `{"viewerDevices":[{"id":"viewer","publicKey":%q,"label":"browser"}]}`, base64.StdEncoding.EncodeToString(key)); err != nil {
			t.Error(err)
		}
	}))
	defer registry.Close()
	wiring := &daemonWiring{viewerApprovalStore: db.NewViewerDeviceApprovalStore(database)}
	wiring.wireViewerApprovals(registry.Client(), registry.URL, func() string { return "daemon-token" }, ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)))
	service := server.New(server.Config{ViewerApprovals: wiring.viewerApprovals})
	ctx := context.Background()
	if _, err := service.ApproveViewerDevice(ctx, connect.NewRequest(&pb.ApproveViewerDeviceRequest{ViewerDeviceId: "viewer", Fingerprint: rosterFingerprint(t, nil, key)})); err != nil {
		t.Fatal(err)
	}
	approval, err := wiring.viewerApprovals.Get(ctx, "viewer")
	if err != nil || approval.Label != "browser" || approval.PublicKey[0] != 7 {
		t.Fatalf("stored approval: %#v %v", approval, err)
	}
	carried, err := wiring.rosterCarryOverDevices(ctx)
	wantID, idErr := core.LegacyDeviceID(key)
	if err != nil || idErr != nil || len(carried) != 1 || carried[0].ID != wantID || carried[0].CloudID != "viewer" || len(carried[0].SigningPub) != 0 || !bytes.Equal(carried[0].SealingPub, key) {
		t.Fatalf("legacy carry-over: %+v %v", carried, err)
	}
	revoked, cancel := wiring.viewerApprovals.Subscribe("viewer")
	defer cancel()
	if _, err := service.RevokeViewerDevice(ctx, connect.NewRequest(&pb.RevokeViewerDeviceRequest{ViewerDeviceId: "viewer"})); err != nil {
		t.Fatal(err)
	}
	if _, err := wiring.viewerApprovals.Get(ctx, "viewer"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("revocation retained approval: %v", err)
	}
	select {
	case <-revoked:
	default:
		t.Fatal("no revocation signal")
	}
}

func TestViewerApprovalWiringWithSigningKey(t *testing.T) {
	database, err := db.OpenInMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := migrate.Run(database, migrations.FS); err != nil {
		t.Fatal(err)
	}
	pub := bytes.Repeat([]byte{7}, 32)
	signingPub := bytes.Repeat([]byte{8}, 32)
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer daemon-token" {
			t.Error("missing daemon bearer")
		}
		w.Header().Set("Content-Type", "application/json")
		if _, err := fmt.Fprintf(w, `{"viewerDevices":[{"id":"viewer-v2","publicKey":%q,"signingPublicKey":%q,"label":"signed-browser"}]}`,
			base64.StdEncoding.EncodeToString(pub),
			base64.StdEncoding.EncodeToString(signingPub),
		); err != nil {
			t.Error(err)
		}
	}))
	defer registry.Close()
	wiring := &daemonWiring{viewerApprovalStore: db.NewViewerDeviceApprovalStore(database)}
	wiring.wireViewerApprovals(registry.Client(), registry.URL, func() string { return "daemon-token" }, ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)))
	service := server.New(server.Config{ViewerApprovals: wiring.viewerApprovals})
	ctx := context.Background()

	listResp, err := service.ListViewerDevices(ctx, connect.NewRequest(&pb.ListLocalViewerDevicesRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	wantV2 := rosterFingerprint(t, signingPub, pub)
	if len(listResp.Msg.Devices) != 1 || listResp.Msg.Devices[0].Fingerprint != wantV2 || !listResp.Msg.Devices[0].HasSigningKey {
		t.Fatalf("unexpected pending list: %+v", listResp.Msg.Devices)
	}
	if _, err := service.ApproveViewerDevice(ctx, connect.NewRequest(&pb.ApproveViewerDeviceRequest{
		ViewerDeviceId: "viewer-v2",
		Fingerprint:    rosterFingerprint(t, nil, pub),
	})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("expected v1 fingerprint refusal, got %v", err)
	}
	if _, err := service.ApproveViewerDevice(ctx, connect.NewRequest(&pb.ApproveViewerDeviceRequest{
		ViewerDeviceId: "viewer-v2",
		Fingerprint:    wantV2,
	})); err != nil {
		t.Fatal(err)
	}
	approval, err := wiring.viewerApprovals.Get(ctx, "viewer-v2")
	if err != nil || approval.Label != "signed-browser" || !bytes.Equal(approval.PublicKey, pub) || !bytes.Equal(approval.SigningPublicKey, signingPub) {
		t.Fatalf("stored approval: %#v %v", approval, err)
	}
	carried, err := wiring.rosterCarryOverDevices(ctx)
	wantID, idErr := core.DeviceID(signingPub)
	if err != nil || idErr != nil || len(carried) != 1 || carried[0].ID != wantID || carried[0].CloudID != "viewer-v2" || !bytes.Equal(carried[0].SigningPub, signingPub) || !bytes.Equal(carried[0].SealingPub, pub) {
		t.Fatalf("signed carry-over: %+v %v", carried, err)
	}
	if _, err := wiring.commandSigningKeys().Get(ctx, "viewer-v2"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("local pin admitted as a roster command signer: %v", err)
	}
}

func rosterFingerprint(t *testing.T, signing, sealing []byte) string {
	t.Helper()
	fp, err := core.Fingerprint(signing, sealing)
	if err != nil {
		t.Fatal(err)
	}
	return fp
}
