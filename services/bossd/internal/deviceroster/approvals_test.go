package deviceroster

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"
)

type rosterLegacyReader struct{ revoked chan struct{} }

func (r *rosterLegacyReader) Get(_ context.Context, id string) (*domain.ViewerDeviceApproval, error) {
	return &domain.ViewerDeviceApproval{ViewerDeviceID: id, PublicKey: bytes.Repeat([]byte{5}, 32)}, nil
}
func (r *rosterLegacyReader) Subscribe(string) (<-chan struct{}, func()) { return r.revoked, func() {} }

func TestRosterLegacyFallbackCannotBypassRevocation(t *testing.T) {
	ctx := context.Background()
	relay := &rosterRelay{}
	s := newRosterTestService(t, rosterKey(1), relay, &rosterMemoryStore{})
	if err := s.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	subject := rosterSubject()
	if err := s.SignAdd(ctx, subject); err != nil {
		t.Fatal(err)
	}
	local := &rosterLegacyReader{revoked: make(chan struct{})}
	reader := CombineApprovals(s, local)
	approval, err := reader.Get(ctx, subject.CloudID)
	if err != nil || !bytes.Equal(approval.PublicKey, subject.SealingPub) {
		t.Fatalf("roster did not answer first: %+v %v", approval, err)
	}
	approval, err = reader.Get(ctx, "local-only")
	if err != nil || !bytes.Equal(approval.PublicKey, bytes.Repeat([]byte{5}, 32)) {
		t.Fatalf("legacy fallback lost: %+v %v", approval, err)
	}
	ch, cancel := reader.Subscribe(subject.CloudID)
	defer cancel()
	if err := s.SignRevoke(ctx, subject.ID); err != nil {
		t.Fatal(err)
	}
	<-ch
	if _, err := reader.Get(ctx, subject.CloudID); !errors.Is(err, ErrRevoked) {
		t.Fatalf("local pin bypassed roster revocation: %v", err)
	}
	cancel()
	cancel()
	localCh, stop := reader.Subscribe("local-only")
	close(local.revoked)
	<-localCh
	stop()
}

func TestRosterRefreshNotificationsAndPeriodicRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		relay := &rosterRelay{}
		s := newRosterTestService(t, rosterKey(1), relay, &rosterMemoryStore{})
		done := safego.Go(zerolog.Nop(), func() { s.Run(ctx) })
		synctest.Wait()
		if s.Status().State != Member {
			t.Fatalf("startup did not sync: %+v", s.Status())
		}
		relay.mu.Lock()
		relay.mutate = func(_ []core.Record, _ *core.Head) ([]core.Record, *core.Head) { return nil, nil }
		relay.mu.Unlock()
		s.RequestSync()
		s.RequestSync()
		synctest.Wait()
		if s.Status().State != Unverified {
			t.Fatal("push did not trigger verification")
		}
		relay.mu.Lock()
		relay.mutate = nil
		relay.mu.Unlock()
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		if s.Status().State != Member {
			t.Fatal("periodic sync did not restore verified status")
		}
		s.RecordJoinRequest("b")
		s.RecordJoinRequest("a")
		s.RecordJoinRequest("b")
		s.RecordJoinRequest("")
		if ids := s.PendingJoinRequests(); len(ids) != 2 || ids[0] != "a" || ids[1] != "b" {
			t.Fatalf("pending joins: %v", ids)
		}
		cancel()
		<-done
	})
}

func TestRosterRegistrationRecoveryUsesLocalUserID(t *testing.T) {
	ctx := context.Background()
	relay := &rosterRelay{}
	owner := Scope{AccountScope: "login-a"}
	stores := map[string]*rosterMemoryStore{}
	s, err := New(Config{DaemonID: "daemon", IdentityKey: rosterKey(1), Remote: relay, ResolveScope: func() Scope { return owner }, StoreForScope: func(scope string) Store {
		if stores[scope] == nil {
			stores[scope] = &rosterMemoryStore{}
		}
		return stores[scope]
	}, Logger: zerolog.Nop()})
	if err != nil {
		t.Fatal(err)
	}
	s.RecordJoinRequest("pending-before-first-sync")
	if err := s.Sync(ctx); err == nil {
		t.Fatal("created a roster without the registered owner's local user ID")
	}
	owner.UserID = "user"
	if err := s.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if ids := s.PendingJoinRequests(); len(ids) != 1 || ids[0] != "pending-before-first-sync" {
		t.Fatalf("startup lost pending join: %v", ids)
	}
	if err := s.SignAdd(ctx, rosterSubject()); err != nil {
		t.Fatal(err)
	}
	ch, cancel := s.Subscribe(rosterSubject().ID)
	defer cancel()
	owner.UserID = "another-user"
	if _, err := s.Get(ctx, rosterSubject().ID); err == nil {
		t.Fatal("old-account roster trusted after owner switch")
	}
	if _, err := s.SigningKey(ctx, rosterSubject().ID); err == nil {
		t.Fatal("old-account signing key trusted after owner switch")
	}
	s.Invalidate()
	select {
	case <-ch:
	default:
		t.Fatal("owner switch did not terminate prior attaches")
	}
	relay.mu.Lock()
	relay.records = nil
	relay.mu.Unlock()
	pinned := stores["login-a"].snapshot.Head.EntryHash
	if err := s.Sync(ctx); err == nil {
		t.Fatal("cloud-reported user ID change bypassed the account's pinned roster")
	}
	if len(stores) != 1 || stores["login-a"].snapshot.Head.EntryHash != pinned {
		t.Fatal("cloud ID change replaced the saved pin")
	}
	owner.AccountScope = "login-b"
	if err := s.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if stores["login-b"].snapshot.Head == nil || stores["login-a"].snapshot.Head == nil {
		t.Fatal("owners did not retain isolated pins")
	}
	if _, err := s.Get(ctx, rosterSubject().ID); err == nil {
		t.Fatal("old owner's browser carried across accounts")
	}
	if _, err := s.SigningKey(ctx, rosterSubject().ID); err == nil {
		t.Fatal("old owner's signing key carried across accounts")
	}
}

func TestRosterOwnerChangeCannotRestoreRevokedLegacyPin(t *testing.T) {
	for _, reportedUserID := range []string{"changed-user", ""} {
		t.Run("reported-owner-"+reportedUserID, func(t *testing.T) {
			ctx := context.Background()
			relay := &rosterRelay{}
			owner := Scope{UserID: "user", AccountScope: "login-a"}
			store := &rosterMemoryStore{}
			s, err := New(Config{DaemonID: "daemon", IdentityKey: rosterKey(1), Remote: relay, Store: store, ResolveScope: func() Scope { return owner }, Logger: zerolog.Nop()})
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Sync(ctx); err != nil {
				t.Fatal(err)
			}
			subject := rosterSubject()
			if err := s.SignAdd(ctx, subject); err != nil {
				t.Fatal(err)
			}
			if err := s.SignRevoke(ctx, subject.ID); err != nil {
				t.Fatal(err)
			}
			reader := CombineApprovals(s, &rosterLegacyReader{revoked: make(chan struct{})})
			owner.UserID = reportedUserID
			s.Invalidate()
			assertDenied := func() {
				t.Helper()
				for _, id := range []string{subject.ID, subject.CloudID} {
					if approval, err := reader.Get(ctx, id); err == nil || errors.Is(err, domain.ErrNotFound) {
						t.Fatalf("reported owner change restored revoked legacy pin %s: %+v %v", id, approval, err)
					}
				}
			}
			assertDenied()
			if err := s.Sync(ctx); err == nil {
				t.Fatal("accepted a changed reported owner against the pinned roster")
			}
			assertDenied()
			owner.UserID = "user"
			if err := s.Sync(ctx); err != nil {
				t.Fatal(err)
			}
			for _, id := range []string{subject.ID, subject.CloudID} {
				if _, err := reader.Get(ctx, id); !errors.Is(err, ErrRevoked) {
					t.Fatalf("revocation lost after correct owner returned: %v", err)
				}
			}
		})
	}
}

func TestRosterFirstVerifiedRevocationClosesLegacyAttach(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		relay := &rosterRelay{}
		root := newRosterTestService(t, rosterKey(1), relay, &rosterMemoryStore{})
		if err := root.Sync(ctx); err != nil {
			t.Fatal(err)
		}
		subject := rosterSubject()
		if err := root.SignAdd(ctx, subject); err != nil {
			t.Fatal(err)
		}
		if err := root.SignRevoke(ctx, subject.ID); err != nil {
			t.Fatal(err)
		}
		peer := newRosterTestService(t, rosterKey(2), relay, &rosterMemoryStore{})
		local := &rosterLegacyReader{revoked: make(chan struct{})}
		reader := CombineApprovals(peer, local)
		ch, cancel := reader.Subscribe(subject.CloudID)
		defer cancel()
		if _, err := reader.Get(ctx, subject.CloudID); err != nil {
			t.Fatal("legacy attach should precede first sync")
		}
		if err := peer.Sync(ctx); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		select {
		case <-ch:
		default:
			t.Fatal("first verified revocation left a legacy attach live")
		}
	})
}

func TestRosterReplacementCloudAliasSurvivesRepeatedSync(t *testing.T) {
	ctx := context.Background()
	relay := &rosterRelay{}
	root := newRosterTestService(t, rosterKey(1), relay, &rosterMemoryStore{})
	if err := root.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	old := rosterSubject()
	if err := root.SignAdd(ctx, old); err != nil {
		t.Fatal(err)
	}
	if err := root.SignRevoke(ctx, old.ID); err != nil {
		t.Fatal(err)
	}
	replacement := old
	replacement.SigningPub = rosterKey(10).Public().(ed25519.PublicKey)
	replacement.ID, _ = core.DeviceID(replacement.SigningPub)
	if err := root.SignAdd(ctx, replacement); err != nil {
		t.Fatal(err)
	}
	ch, cancel := root.Subscribe(replacement.CloudID)
	defer cancel()
	if err := root.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
		t.Fatal("prior revocation ended the replacement device's attach")
	default:
	}
	if _, err := root.Get(ctx, replacement.CloudID); err != nil {
		t.Fatal(err)
	}
}

func TestRosterOnlyBrowserResolvesByRosterIDAndRevokes(t *testing.T) {
	ctx := context.Background()
	relay := &rosterRelay{}
	s := newRosterTestService(t, rosterKey(1), relay, &rosterMemoryStore{})
	if err := s.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	subject := rosterSubject()
	subject.CloudID = ""
	if err := s.SignAdd(ctx, subject); err != nil {
		t.Fatal(err)
	}
	approval, err := s.Get(ctx, subject.ID)
	if err != nil {
		t.Fatalf("Get(%q) failed: %v", subject.ID, err)
	}
	if approval.ViewerDeviceID != subject.ID || !bytes.Equal(approval.PublicKey, subject.SealingPub) || !bytes.Equal(approval.SigningPublicKey, subject.SigningPub) {
		t.Fatalf("unexpected approval for roster-only browser: %+v", approval)
	}
	signingKey, err := s.SigningKey(ctx, subject.ID)
	if err != nil || !bytes.Equal(signingKey, subject.SigningPub) {
		t.Fatalf("SigningKey(%q) = (%x, %v), want %x", subject.ID, signingKey, err, subject.SigningPub)
	}
	if _, err := s.Get(ctx, ""); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("empty ID Get matched roster-only browser: %v", err)
	}
	if _, err := s.SigningKey(ctx, ""); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("empty ID SigningKey matched roster-only browser: %v", err)
	}
	ch, cancel := s.Subscribe(subject.ID)
	defer cancel()
	if err := s.SignRevoke(ctx, subject.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
	default:
		t.Fatal("revocation did not notify roster-ID subscriber")
	}
	if _, err := s.Get(ctx, subject.ID); !errors.Is(err, ErrRevoked) {
		t.Fatalf("revoked roster-only browser Get = %v, want %v", err, ErrRevoked)
	}
	if _, err := s.SigningKey(ctx, subject.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("revoked roster-only browser SigningKey = %v, want %v", err, domain.ErrNotFound)
	}
}

func TestHostedServiceCommandSigningAndApprovalExclusion_DeviceRoster_AC294301(t *testing.T) {
	ctx := context.Background()
	s := newRosterTestService(t, rosterKey(1), &rosterRelay{}, &rosterMemoryStore{})
	if err := s.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	subject := rosterSubject()
	subject.Kind = core.DeviceKindHostedService
	subject.Label = "Bossanova hosted MCP gateway"
	subject.CloudID = ""
	if err := s.SignAdd(ctx, subject); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, subject.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("hosted-service Get(%q) = %v, want ErrNotFound", subject.ID, err)
	}
	signingKey, err := s.SigningKey(ctx, subject.ID)
	if err != nil || !bytes.Equal(signingKey, subject.SigningPub) {
		t.Fatalf("active hosted-service SigningKey(%q) = (%x, %v), want %x", subject.ID, signingKey, err, subject.SigningPub)
	}
	if err := s.SignRevoke(ctx, subject.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, subject.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("revoked hosted-service Get(%q) = %v, want ErrNotFound", subject.ID, err)
	}
	if _, err := s.SigningKey(ctx, subject.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("revoked hosted-service SigningKey(%q) = %v, want ErrNotFound", subject.ID, err)
	}
}
