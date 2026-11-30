package db

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/recurser/bossalib/contract/cloud/sqlutil"
	"github.com/recurser/bossd/internal/dbtest"
)

func TestViewerCommandNonceStoreRecordAndReplay(t *testing.T) {
	ctx := context.Background()
	store := NewViewerCommandNonceStore(setupTestDB(t))

	now := time.Date(2026, 11, 30, 12, 0, 0, 123_000_000, time.UTC)
	expiresAt := now.Add(6 * time.Minute)
	nonceA := bytes.Repeat([]byte{0x01}, 16)
	nonceB := bytes.Repeat([]byte{0x02}, 16)

	fresh, err := store.Record(ctx, "device-a", nonceA, expiresAt, now)
	if err != nil {
		t.Fatalf("first record: %v", err)
	}
	if !fresh {
		t.Fatal("first record returned replay, want fresh")
	}

	replay, err := store.Record(ctx, "device-a", nonceA, expiresAt, now.Add(time.Second))
	if err != nil {
		t.Fatalf("replay record: %v", err)
	}
	if replay {
		t.Fatal("replay record returned fresh, want replay")
	}

	otherDevice, err := store.Record(ctx, "device-b", nonceA, expiresAt, now.Add(2*time.Second))
	if err != nil {
		t.Fatalf("other device record: %v", err)
	}
	if !otherDevice {
		t.Fatal("same nonce on another device returned replay, want fresh")
	}

	otherNonce, err := store.Record(ctx, "device-a", nonceB, expiresAt, now.Add(3*time.Second))
	if err != nil {
		t.Fatalf("other nonce record: %v", err)
	}
	if !otherNonce {
		t.Fatal("different nonce on same device returned replay, want fresh")
	}
}

func TestViewerCommandNonceStorePrunesExpired(t *testing.T) {
	ctx := context.Background()
	database := setupTestDB(t)
	store := NewViewerCommandNonceStore(database)

	t0 := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	expiredNonce := bytes.Repeat([]byte{0x10}, 16)
	boundaryNonce := bytes.Repeat([]byte{0x11}, 16)
	liveNonce := bytes.Repeat([]byte{0x12}, 16)
	triggerNonce := bytes.Repeat([]byte{0x13}, 16)

	jst := time.FixedZone("JST", 9*60*60)
	if ok, err := store.Record(ctx, "device-a", expiredNonce, t0.Add(5*time.Minute).In(jst), t0.In(jst)); err != nil || !ok {
		t.Fatalf("record expiredNonce: ok=%v err=%v", ok, err)
	}
	if ok, err := store.Record(ctx, "device-a", boundaryNonce, t0.Add(6*time.Minute), t0); err != nil || !ok {
		t.Fatalf("record boundaryNonce: ok=%v err=%v", ok, err)
	}
	if ok, err := store.Record(ctx, "device-a", liveNonce, t0.Add(10*time.Minute), t0); err != nil || !ok {
		t.Fatalf("record liveNonce: ok=%v err=%v", ok, err)
	}

	t1 := t0.Add(6 * time.Minute)
	if ok, err := store.Record(ctx, "device-a", triggerNonce, t1.Add(6*time.Minute), t1); err != nil || !ok {
		t.Fatalf("record triggerNonce: ok=%v err=%v", ok, err)
	}

	countRow := func(nonce []byte) int {
		t.Helper()
		var count int
		if err := database.QueryRowContext(
			ctx,
			`SELECT COUNT(*) FROM viewer_command_nonces WHERE viewer_device_id = ? AND nonce = ?`,
			"device-a", nonce,
		).Scan(&count); err != nil {
			t.Fatalf("query nonce: %v", err)
		}
		return count
	}

	if got := countRow(expiredNonce); got != 0 {
		t.Fatalf("expiredNonce count = %d, want 0", got)
	}
	if got := countRow(boundaryNonce); got != 0 {
		t.Fatalf("boundaryNonce count = %d, want 0", got)
	}
	if got := countRow(liveNonce); got != 1 {
		t.Fatalf("liveNonce count = %d, want 1", got)
	}
	if got := countRow(triggerNonce); got != 1 {
		t.Fatalf("triggerNonce count = %d, want 1", got)
	}
}

func TestViewerCommandNonceStorePersistsAcrossRestart(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "bossd.db")

	db1, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open db1: %v", err)
	}
	dbtest.Apply(t, db1)

	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	expiresAt := now.Add(6 * time.Minute)
	nonce := bytes.Repeat([]byte{0xab}, 16)

	store1 := NewViewerCommandNonceStore(db1)
	fresh, err := store1.Record(ctx, "device-persist", nonce, expiresAt, now)
	if err != nil {
		t.Fatalf("record on db1: %v", err)
	}
	if !fresh {
		t.Fatal("initial record returned replay, want fresh")
	}
	if err := db1.Close(); err != nil {
		t.Fatalf("close db1: %v", err)
	}

	db2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen db2: %v", err)
	}
	t.Cleanup(func() { _ = db2.Close() })

	store2 := NewViewerCommandNonceStore(db2)
	replay, err := store2.Record(ctx, "device-persist", nonce, expiresAt, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("record on db2: %v", err)
	}
	if replay {
		t.Fatal("reopened store accepted replayed nonce, want replay refusal")
	}
}

func TestViewerCommandNonceStoreValidation(t *testing.T) {
	ctx := context.Background()
	database := setupTestDB(t)
	store := NewViewerCommandNonceStore(database)

	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	expiresAt := now.Add(6 * time.Minute)
	validNonce := bytes.Repeat([]byte{0x05}, 16)

	cases := []struct {
		name      string
		deviceID  string
		nonce     []byte
		expiresAt time.Time
	}{
		{name: "empty device id", deviceID: "", nonce: validNonce, expiresAt: expiresAt},
		{name: "whitespace device id", deviceID: "   \t ", nonce: validNonce, expiresAt: expiresAt},
		{name: "nil nonce", deviceID: "device-a", nonce: nil, expiresAt: expiresAt},
		{name: "empty nonce", deviceID: "device-a", nonce: []byte{}, expiresAt: expiresAt},
		{name: "short nonce 15 bytes", deviceID: "device-a", nonce: make([]byte, 15), expiresAt: expiresAt},
		{name: "long nonce 17 bytes", deviceID: "device-a", nonce: make([]byte, 17), expiresAt: expiresAt},
		{name: "zero expiresAt", deviceID: "device-a", nonce: validNonce, expiresAt: time.Time{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, err := store.Record(ctx, tc.deviceID, tc.nonce, tc.expiresAt, now)
			if err == nil {
				t.Fatalf("Record succeeded (ok=%v), want validation error", ok)
			}
			if ok {
				t.Fatal("Record returned ok=true alongside error")
			}
		})
	}

	futureExpiry := time.Now().UTC().Add(6 * time.Minute)
	ok, err := store.Record(ctx, "device-default-now", validNonce, futureExpiry, time.Time{})
	if err != nil || !ok {
		t.Fatalf("record with zero now: ok=%v err=%v", ok, err)
	}
	var createdAt string
	if err := database.QueryRowContext(
		ctx,
		`SELECT created_at FROM viewer_command_nonces WHERE viewer_device_id = ? AND nonce = ?`,
		"device-default-now", validNonce,
	).Scan(&createdAt); err != nil {
		t.Fatalf("read created_at: %v", err)
	}
	if sqlutil.ParseTime(createdAt).IsZero() {
		t.Fatalf("created_at = %q, want valid timestamp", createdAt)
	}
}

func TestViewerCommandNonceConstraint(t *testing.T) {
	database := setupTestDB(t)
	ctx := context.Background()
	expiresAt := sqlutil.FormatTime(time.Date(2026, 11, 30, 12, 6, 0, 0, time.UTC))

	for _, nonce := range []any{nil, []byte{}, make([]byte, 15), make([]byte, 17), "1234567890123456"} {
		if _, err := database.ExecContext(
			ctx,
			`INSERT INTO viewer_command_nonces (viewer_device_id, nonce, expires_at) VALUES (?, ?, ?)`,
			"invalid", nonce, expiresAt,
		); err == nil {
			t.Fatalf("accepted invalid nonce %T", nonce)
		}
	}
}
