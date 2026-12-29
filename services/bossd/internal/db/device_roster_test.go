package db

import (
	"context"
	"reflect"
	"testing"
	"time"

	rostercontract "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossd/internal/domain"
)

func TestDeviceRosterStoreAtomicScopedSnapshot(t *testing.T) {
	ctx := context.Background()
	database := setupTestDB(t)
	store := NewDeviceRosterStore(database, "user-a")
	empty, err := store.Get(ctx)
	if err != nil || empty.Head != nil || len(empty.Entries) != 0 {
		t.Fatalf("empty snapshot: %+v, %v", empty, err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	hash := [32]byte{1}
	want := domain.DeviceRosterSnapshot{
		Entries: []domain.DeviceRosterEntry{{Seq: 0, Entry: []byte("genesis"), Signature: make([]byte, 64), EntryHash: hash, CreatedAt: now}},
		Head:    &domain.DeviceRosterHead{Seq: 0, EntryHash: hash, VerifiedAt: now},
		NewDevicePolicy: &rostercontract.SignedNewDevicePolicy{
			NewDevicePolicy: rostercontract.NewDevicePolicy{UserScope: "usr_1", Revision: 2, LetsIn: true, SetAt: 9, SignerDeviceID: "dev_1"},
			Signature:       make([]byte, 64),
		},
	}
	if err := store.Set(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(ctx)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("snapshot: %+v, %v", got, err)
	}
	other, err := NewDeviceRosterStore(database, "user-b").Get(ctx)
	if err != nil || other.Head != nil || len(other.Entries) != 0 {
		t.Fatalf("cross-user snapshot: %+v, %v", other, err)
	}
	bad := want
	bad.Entries = append(append([]domain.DeviceRosterEntry(nil), want.Entries...), domain.DeviceRosterEntry{Seq: 1, Entry: []byte("next"), Signature: []byte("invalid"), EntryHash: [32]byte{2}, CreatedAt: now})
	bad.Head = &domain.DeviceRosterHead{Seq: 1, EntryHash: [32]byte{2}, VerifiedAt: now}
	if err := store.Set(ctx, bad); err == nil {
		t.Fatal("invalid write accepted")
	}
	got, err = store.Get(ctx)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("failed write altered snapshot: %+v, %v", got, err)
	}
}
