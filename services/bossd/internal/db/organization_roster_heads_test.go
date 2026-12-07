package db

import (
	"reflect"
	"testing"
	"time"

	org "github.com/recurser/bossalib/contract/cloud/orgroster"
	"github.com/recurser/bossd/internal/domain"
)

func TestOrganizationRosterHeadsPreservePinsAndAccountScope(t *testing.T) {
	database := setupTestDB(t)
	ctx := t.Context()
	store := NewOrganizationRosterHeadStore(database, "account-a")
	record := domain.SignedRosterRecord{Entry: []byte("verified-chain"), Signature: []byte("signature")}
	snapshot := domain.OrganizationRosterSnapshot{Records: []domain.SignedRosterRecord{record}, Head: &domain.DeviceRosterHead{Seq: 0, EntryHash: org.EntryHash(record.Entry), VerifiedAt: time.Now().UTC().Truncate(time.Millisecond)}, Members: map[string]domain.DeviceRosterSnapshot{}}
	if err := store.Set(ctx, "org", snapshot); err != nil {
		t.Fatal(err)
	}
	got, err := NewOrganizationRosterHeadStore(database, "account-a").Get(ctx, "org")
	if err != nil || !reflect.DeepEqual(got, snapshot) {
		t.Fatalf("restart snapshot=%+v err=%v", got, err)
	}
	listed, err := NewOrganizationRosterHeadStore(database, "account-a").List(ctx)
	if err != nil || len(listed) != 1 || !reflect.DeepEqual(listed[0], snapshot) {
		t.Fatalf("listed=%+v err=%v", listed, err)
	}
	for _, other := range []*OrganizationRosterHeadStore{NewOrganizationRosterHeadStore(database, "account-b")} {
		listed, err := other.List(ctx)
		if err != nil || len(listed) != 0 {
			t.Fatalf("cross-account list=%+v err=%v", listed, err)
		}
		got, err := other.Get(ctx, "org")
		if err != nil || got.Head != nil {
			t.Fatalf("cross-account snapshot=%+v err=%v", got, err)
		}
	}
	fork := snapshot
	fork.Records = []domain.SignedRosterRecord{{Entry: []byte("fork")}}
	fork.Head = &domain.DeviceRosterHead{EntryHash: org.EntryHash(fork.Records[0].Entry)}
	if err := store.Set(ctx, "org", fork); err == nil {
		t.Fatal("fork replaced pin")
	}
	got, err = store.Get(ctx, "org")
	if err != nil || !reflect.DeepEqual(got, snapshot) {
		t.Fatalf("rejected write changed pin: %+v %v", got, err)
	}
}
