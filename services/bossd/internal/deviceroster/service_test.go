package deviceroster

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"sync"
	"testing"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"
)

type rosterMemoryStore struct {
	snapshot domain.DeviceRosterSnapshot
	fail     bool
}

func (s *rosterMemoryStore) Get(context.Context) (domain.DeviceRosterSnapshot, error) {
	return s.snapshot, nil
}
func (s *rosterMemoryStore) Set(_ context.Context, v domain.DeviceRosterSnapshot) error {
	if s.fail {
		return errors.New("disk unavailable")
	}
	s.snapshot = v
	return nil
}

type rosterRelay struct {
	mu           sync.Mutex
	records      []core.Record
	mutate       func([]core.Record, *core.Head) ([]core.Record, *core.Head)
	conflictOnce bool
	appends      int
	policy       *core.SignedNewDevicePolicy
}

func (r *rosterRelay) List(_ context.Context, since uint64) (Listing, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var head *core.Head
	if len(r.records) > 0 {
		head = &core.Head{Seq: uint64(len(r.records) - 1), Hash: core.EntryHash(r.records[len(r.records)-1].Entry)}
	}
	var records []core.Record
	if since < uint64(len(r.records)) {
		records = append(records, r.records[since:]...)
	}
	if r.mutate != nil {
		records, head = r.mutate(records, head)
	}
	return Listing{Records: records, Head: head, NewDevicePolicy: r.policy}, nil
}
func (r *rosterRelay) Append(_ context.Context, rec core.Record, prev *core.Head) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.conflictOnce {
		r.conflictOnce = false
		return ErrHeadMismatch
	}
	if len(r.records) == 0 {
		if prev != nil {
			return ErrHeadMismatch
		}
	} else if prev == nil || prev.Seq != uint64(len(r.records)-1) || prev.Hash != core.EntryHash(r.records[len(r.records)-1].Entry) {
		return ErrHeadMismatch
	}
	r.records = append(r.records, rec)
	r.appends++
	return nil
}
func rosterKey(n byte) ed25519.PrivateKey { return ed25519.NewKeyFromSeed(bytes.Repeat([]byte{n}, 32)) }
func newRosterTestService(t *testing.T, key ed25519.PrivateKey, relay Remote, store *rosterMemoryStore) *Service {
	t.Helper()
	s, err := New(Config{UserScope: "user", DaemonID: "daemon", IdentityKey: key, Remote: relay, Store: store, Logger: zerolog.Nop()})
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func rosterSubject() core.Device {
	key := rosterKey(9)
	pub := key.Public().(ed25519.PublicKey)
	id, _ := core.DeviceID(pub)
	return core.Device{ID: id, Kind: core.DeviceKindBrowser, SigningPub: pub, SealingPub: bytes.Repeat([]byte{7}, 32), CloudID: "cloud-browser", Label: "Browser"}
}

func TestRosterApprovalAndRevocation_DeviceRoster_AC284701_AC284702(t *testing.T) {
	ctx := context.Background()
	relay := &rosterRelay{}
	root := newRosterTestService(t, rosterKey(1), relay, &rosterMemoryStore{})
	if err := root.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if root.Status().State != Member {
		t.Fatalf("status: %+v", root.Status())
	}
	subject := rosterSubject()
	if err := root.SignAdd(ctx, subject); err != nil {
		t.Fatal(err)
	}
	other := newRosterTestService(t, rosterKey(2), relay, &rosterMemoryStore{})
	if err := other.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if other.Status().State != NotMember {
		t.Fatalf("status: %+v", other.Status())
	}
	if err := other.SignRevoke(ctx, subject.ID); !errors.Is(err, ErrNotMember) {
		t.Fatalf("non-member signed: %v", err)
	}
	for _, s := range []*Service{root, other} {
		for _, id := range []string{subject.ID, subject.CloudID} {
			a, err := s.Get(ctx, id)
			if err != nil || !bytes.Equal(a.PublicKey, subject.SealingPub) {
				t.Fatalf("approval %s: %+v %v", id, a, err)
			}
		}
		if _, err := s.Get(ctx, "unknown"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("unknown approved: %v", err)
		}
	}
	var revoked []<-chan struct{}
	for _, s := range []*Service{root, other} {
		for _, id := range []string{subject.ID, subject.CloudID} {
			ch, cancel := s.Subscribe(id)
			defer cancel()
			revoked = append(revoked, ch)
		}
	}
	if err := root.SignRevoke(ctx, subject.ID); err != nil {
		t.Fatal(err)
	}
	if err := other.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	for _, ch := range revoked {
		select {
		case <-ch:
		default:
			t.Fatal("revocation subscriber still open")
		}
	}
	for _, s := range []*Service{root, other} {
		for _, id := range []string{subject.ID, subject.CloudID} {
			if _, err := s.Get(ctx, id); !errors.Is(err, ErrRevoked) {
				t.Fatalf("revoked approved: %v", err)
			}
		}
	}
}

func TestRosterRejectsUnverifiedChanges_DeviceRoster_AC284703(t *testing.T) {
	for _, kind := range []string{"signature", "alter", "reorder", "rollback", "fork", "head", "save"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			relay := &rosterRelay{}
			store := &rosterMemoryStore{}
			s := newRosterTestService(t, rosterKey(1), relay, store)
			if err := s.Sync(ctx); err != nil {
				t.Fatal(err)
			}
			subject := rosterSubject()
			if err := s.SignAdd(ctx, subject); err != nil {
				t.Fatal(err)
			}
			before := s.Status().Head
			if err := s.SignRevoke(ctx, subject.ID); err != nil {
				t.Fatal(err)
			}
			before = s.Status().Head
			if kind == "save" {
				store.fail = true
			} else {
				relay.mutate = func(records []core.Record, head *core.Head) ([]core.Record, *core.Head) {
					switch kind {
					case "rollback":
						return nil, nil
					case "fork":
						return nil, &core.Head{Seq: before.Seq, Hash: [32]byte{99}}
					case "head":
						return nil, &core.Head{Seq: before.Seq + 1, Hash: [32]byte{99}}
					default:
						bad := core.Record{Entry: append([]byte(nil), relay.records[1].Entry...), Signature: append([]byte(nil), relay.records[1].Signature...)}
						if kind == "signature" {
							bad.Signature[0] ^= 1
						}
						if kind == "alter" {
							bad.Entry[len(bad.Entry)-1] ^= 1
						}
						return []core.Record{bad}, head
					}
				}
			}
			if err := s.Sync(ctx); err == nil {
				t.Fatal("unverified sync accepted")
			}
			if s.Status().Head != before || s.Status().Reason == "" {
				t.Fatalf("lost pinned head/status: %+v", s.Status())
			}
			if _, err := s.Get(ctx, subject.ID); !errors.Is(err, ErrRevoked) {
				t.Fatalf("revoked device restored: %v", err)
			}
			if store.snapshot.Head.Seq != before.Seq {
				t.Fatal("unverified chain persisted")
			}
		})
	}
}

type rosterGenesisRaceRelay struct {
	*rosterRelay
	arrived chan struct{}
	release chan struct{}
}

func (r *rosterGenesisRaceRelay) List(ctx context.Context, since uint64) (Listing, error) {
	listing, err := r.rosterRelay.List(ctx, since)
	if listing.Head == nil {
		r.arrived <- struct{}{}
		<-r.release
	}
	return listing, err
}

func TestRosterGenesisRace_DeviceRoster_AC284704(t *testing.T) {
	ctx := context.Background()
	relay := &rosterGenesisRaceRelay{rosterRelay: &rosterRelay{}, arrived: make(chan struct{}, 2), release: make(chan struct{})}
	a := newRosterTestService(t, rosterKey(1), relay, &rosterMemoryStore{})
	b := newRosterTestService(t, rosterKey(2), relay, &rosterMemoryStore{})
	var wg sync.WaitGroup
	wg.Add(2)
	start := make(chan struct{})
	errs := make(chan error, 2)
	doneA := safego.Go(zerolog.Nop(), func() { defer wg.Done(); <-start; errs <- a.Sync(ctx) })
	doneB := safego.Go(zerolog.Nop(), func() { defer wg.Done(); <-start; errs <- b.Sync(ctx) })
	close(start)
	<-relay.arrived
	<-relay.arrived
	close(relay.release)
	wg.Wait()
	<-doneA
	<-doneB
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if relay.appends != 1 || len(relay.records) != 1 {
		t.Fatalf("roots: %d", relay.appends)
	}
	if a.Status().State == b.Status().State {
		t.Fatalf("membership: %+v %+v", a.Status(), b.Status())
	}
}

func TestRosterRestartAndHeadMismatch(t *testing.T) {
	ctx := context.Background()
	relay := &rosterRelay{}
	store := &rosterMemoryStore{}
	s := newRosterTestService(t, rosterKey(1), relay, store)
	if err := s.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	relay.conflictOnce = true
	if err := s.SignAdd(ctx, rosterSubject()); err != nil {
		t.Fatal(err)
	}
	restarted := newRosterTestService(t, rosterKey(1), relay, store)
	if err := restarted.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.Get(ctx, rosterSubject().ID); err != nil {
		t.Fatal(err)
	}
	relay.mutate = func(_ []core.Record, _ *core.Head) ([]core.Record, *core.Head) { return nil, nil }
	if err := restarted.Sync(ctx); err == nil {
		t.Fatal("restart lost rollback pin")
	}
	if _, err := restarted.Get(ctx, rosterSubject().ID); err != nil {
		t.Fatal("last verified roster lost")
	}
}

func frameRosterEntry(fields ...[]byte) []byte {
	buf := append([]byte(nil), core.DomainEntry...)
	for _, f := range fields {
		buf = binary.BigEndian.AppendUint32(buf, uint32(len(f)))
		buf = append(buf, f...)
	}
	return buf
}

func TestRosterSyncAndDevicesPreserveUnknownEntryKind(t *testing.T) {
	ctx := context.Background()
	key := rosterKey(1)
	pub := key.Public().(ed25519.PublicKey)
	ownID, err := core.DeviceID(pub)
	if err != nil {
		t.Fatal(err)
	}
	relay := &rosterRelay{}
	store := &rosterMemoryStore{}
	s := newRosterTestService(t, key, relay, store)
	if err := s.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	before := s.Status().Head

	var seqBuf [8]byte
	binary.BigEndian.PutUint64(seqBuf[:], before.Seq+1)
	var createdBuf [8]byte
	binary.BigEndian.PutUint64(createdBuf[:], 1700000001)
	unknownEntry := frameRosterEntry(
		[]byte{core.EntryVersion},
		[]byte("user"),
		seqBuf[:],
		before.Hash[:],
		[]byte("future_kind"),
		[]byte(ownID),
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		createdBuf[:],
		[]byte(ownID),
	)
	unknownRec := core.Record{
		Entry:     unknownEntry,
		Signature: ed25519.Sign(key, unknownEntry),
	}
	unknownHead := core.Head{Seq: before.Seq + 1, Hash: core.EntryHash(unknownEntry)}
	relay.mutate = func(_ []core.Record, _ *core.Head) ([]core.Record, *core.Head) {
		return []core.Record{unknownRec}, &unknownHead
	}

	if err := s.Sync(ctx); !errors.Is(err, core.ErrUnknownEntryKind) {
		t.Fatalf("Sync err = %v, want core.ErrUnknownEntryKind", err)
	}
	if _, err := s.Devices(ctx); !errors.Is(err, core.ErrUnknownEntryKind) {
		t.Fatalf("Devices err = %v, want core.ErrUnknownEntryKind", err)
	}
	if s.Status().Head != before || s.Status().State != Unverified {
		t.Fatalf("status after unknown entry kind = %+v, want Unverified with retained head %+v", s.Status(), before)
	}
	if store.snapshot.Head.Seq != before.Seq {
		t.Fatalf("unverified unknown-kind chain persisted: head seq = %d, want %d", store.snapshot.Head.Seq, before.Seq)
	}
}
