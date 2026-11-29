package db

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"
)

func TestViewerDeviceApprovalStoreCRUD(t *testing.T) {
	ctx := context.Background()
	store := NewViewerDeviceApprovalStore(setupTestDB(t))
	if _, err := store.Get(ctx, "missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing get: %v", err)
	}
	empty, err := store.List(ctx)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty list: %v, %v", empty, err)
	}
	now := time.Date(2026, 11, 6, 12, 30, 0, 0, time.UTC)
	approval := &domain.ViewerDeviceApproval{ViewerDeviceID: "device-a", PublicKey: bytes.Repeat([]byte{1}, 32), Label: "Work browser", ApprovedAt: now, CreatedAt: now}
	if err := store.Create(ctx, approval); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(ctx, approval.ViewerDeviceID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ViewerDeviceID != approval.ViewerDeviceID || !bytes.Equal(got.PublicKey, approval.PublicKey) || got.Label != approval.Label || !got.ApprovedAt.Equal(now) || !got.CreatedAt.Equal(now) {
		t.Fatalf("round trip: %+v", got)
	}
	changed := *approval
	changed.PublicKey = bytes.Repeat([]byte{2}, 32)
	if err := store.Create(ctx, &changed); err == nil {
		t.Fatal("duplicate overwrote approval")
	}
	got, err = store.Get(ctx, approval.ViewerDeviceID)
	if err != nil || !bytes.Equal(got.PublicKey, approval.PublicKey) {
		t.Fatalf("duplicate changed key: %+v, %v", got, err)
	}
	second := &domain.ViewerDeviceApproval{ViewerDeviceID: "device-b", PublicKey: bytes.Repeat([]byte{3}, 32), Label: "Phone"}
	if err := store.Create(ctx, second); err != nil {
		t.Fatal(err)
	}
	list, err := store.List(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("list: %+v, %v", list, err)
	}
	if second.ApprovedAt.IsZero() || second.CreatedAt.IsZero() {
		t.Fatal("missing default timestamps")
	}
	if err := store.Delete(ctx, approval.ViewerDeviceID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(ctx, approval.ViewerDeviceID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("deleted get: %v", err)
	}
	list, err = store.List(ctx)
	if err != nil || len(list) != 1 || list[0].ViewerDeviceID != second.ViewerDeviceID {
		t.Fatalf("remaining list: %+v, %v", list, err)
	}
}

func TestViewerDeviceApprovalKeyConstraint(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	for _, key := range []any{nil, []byte{}, make([]byte, 31), make([]byte, 33), "12345678901234567890123456789012"} {
		if _, err := db.ExecContext(ctx, `INSERT INTO viewer_device_approvals (viewer_device_id, public_key, label) VALUES (?, ?, ?)`, "invalid", key, "Invalid"); err == nil {
			t.Fatalf("accepted invalid key %T", key)
		}
	}
}

func TestViewerDeviceApprovalStoreRejectsInvalidApproval(t *testing.T) {
	store := NewViewerDeviceApprovalStore(setupTestDB(t))
	for _, approval := range []*domain.ViewerDeviceApproval{
		nil,
		{PublicKey: make([]byte, 32)},
		{ViewerDeviceID: "device-a", PublicKey: make([]byte, 31)},
		{ViewerDeviceID: "device-a", PublicKey: make([]byte, 33)},
		{ViewerDeviceID: "device-a", PublicKey: make([]byte, 32), SigningPublicKey: make([]byte, 31)},
		{ViewerDeviceID: "device-a", PublicKey: make([]byte, 32), SigningPublicKey: make([]byte, 33)},
	} {
		if err := store.Create(context.Background(), approval); err == nil {
			t.Fatal("accepted invalid approval")
		}
	}
}

func TestViewerDeviceApprovalStoreSigningKeyRoundTrip(t *testing.T) {
	ctx := context.Background()
	store := NewViewerDeviceApprovalStore(setupTestDB(t))
	pubA := bytes.Repeat([]byte{1}, 32)
	signingA := bytes.Repeat([]byte{9}, 32)
	pubB := bytes.Repeat([]byte{2}, 32)
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

	withKey := &domain.ViewerDeviceApproval{
		ViewerDeviceID:   "device-signed",
		PublicKey:        pubA,
		SigningPublicKey: signingA,
		Label:            "Signed browser",
		ApprovedAt:       now,
		CreatedAt:        now,
	}
	if err := store.Create(ctx, withKey); err != nil {
		t.Fatal(err)
	}
	withoutKey := &domain.ViewerDeviceApproval{
		ViewerDeviceID:   "device-legacy",
		PublicKey:        pubB,
		SigningPublicKey: []byte{},
		Label:            "Legacy browser",
		ApprovedAt:       now,
		CreatedAt:        now.Add(time.Second),
	}
	if err := store.Create(ctx, withoutKey); err != nil {
		t.Fatal(err)
	}

	gotSigned, err := store.Get(ctx, withKey.ViewerDeviceID)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotSigned.SigningPublicKey, signingA) {
		t.Fatalf("signed get: got %x, want %x", gotSigned.SigningPublicKey, signingA)
	}

	gotLegacy, err := store.Get(ctx, withoutKey.ViewerDeviceID)
	if err != nil {
		t.Fatal(err)
	}
	if gotLegacy.SigningPublicKey != nil {
		t.Fatalf("legacy get: expected nil signing key, got %x", gotLegacy.SigningPublicKey)
	}

	list, err := store.List(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("list: %+v, %v", list, err)
	}
	if !bytes.Equal(list[0].SigningPublicKey, signingA) || list[1].SigningPublicKey != nil {
		t.Fatalf("list signing keys: %+v, %+v", list[0], list[1])
	}
}

func TestViewerDeviceApprovalSigningKeyConstraint(t *testing.T) {
	database := setupTestDB(t)
	ctx := context.Background()
	validPub := bytes.Repeat([]byte{1}, 32)
	for _, key := range []any{[]byte{}, make([]byte, 31), make([]byte, 33), "12345678901234567890123456789012"} {
		if _, err := database.ExecContext(ctx, `INSERT INTO viewer_device_approvals (viewer_device_id, public_key, signing_public_key, label) VALUES (?, ?, ?, ?)`, "invalid", validPub, key, "Invalid"); err == nil {
			t.Fatalf("accepted invalid signing key %T", key)
		}
	}
	if _, err := database.ExecContext(ctx, `INSERT INTO viewer_device_approvals (viewer_device_id, public_key, signing_public_key, label) VALUES (?, ?, NULL, ?)`, "null-signing", validPub, "Legacy"); err != nil {
		t.Fatalf("rejected NULL signing key: %v", err)
	}
	if _, err := database.ExecContext(ctx, `INSERT INTO viewer_device_approvals (viewer_device_id, public_key, signing_public_key, label) VALUES (?, ?, ?, ?)`, "valid-signing", validPub, bytes.Repeat([]byte{2}, 32), "Signed"); err != nil {
		t.Fatalf("rejected 32-byte signing key: %v", err)
	}
}
