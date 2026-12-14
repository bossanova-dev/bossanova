package deviceroster

import (
	"context"
	"crypto/ed25519"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/rs/zerolog"
)

var errDeviceNotApproved = errors.New("permission_denied: device approval required (DEVICE_NOT_APPROVED)")

type enrollmentOnlyJoinRelay struct {
	base         *joinMemoryRelay
	approved     func() bool
	listRefusals atomic.Int32
}

func (r *enrollmentOnlyJoinRelay) Create(ctx context.Context, payload string) (JoinRequest, error) {
	return r.base.Create(ctx, payload)
}

func (r *enrollmentOnlyJoinRelay) Get(ctx context.Context, id string) (JoinRequest, error) {
	return r.base.Get(ctx, id)
}

func (r *enrollmentOnlyJoinRelay) List(ctx context.Context) ([]JoinRequest, error) {
	if !r.approved() {
		r.listRefusals.Add(1)
		return nil, errDeviceNotApproved
	}
	return r.base.List(ctx)
}

func (r *enrollmentOnlyJoinRelay) Respond(ctx context.Context, id string, step JoinStep) (JoinRequest, error) {
	if !r.approved() && step.Kind != "requester" {
		return JoinRequest{}, errDeviceNotApproved
	}
	return r.base.Respond(ctx, id, step)
}

func (r *enrollmentOnlyJoinRelay) Complete(ctx context.Context, id string) (JoinRequest, error) {
	if !r.approved() {
		return JoinRequest{}, errDeviceNotApproved
	}
	return r.base.Complete(ctx, id)
}

func isActiveOnRosterRelay(relay *rosterRelay, deviceID string) bool {
	relay.mu.Lock()
	records := append([]core.Record(nil), relay.records...)
	relay.mu.Unlock()
	if len(records) == 0 {
		return false
	}
	verified, err := core.Verify("user", records, nil)
	if err != nil {
		return false
	}
	_, ok := verified.Active(deviceID)
	return ok
}

func TestBossdEnrollmentUnderRequire_DeviceRoster_AC300701(t *testing.T) {
	t.Run("genesis", func(t *testing.T) {
		ctx := context.Background()
		relay := &rosterRelay{}
		join := &joinMemoryRelay{requests: map[string]JoinRequest{}}
		svc := newRosterTestService(t, rosterKey(21), relay, &rosterMemoryStore{})
		restricted := &enrollmentOnlyJoinRelay{
			base:     join,
			approved: func() bool { return isActiveOnRosterRelay(relay, svc.id) },
		}
		svc.cfg.JoinRemote = restricted

		svc.processOwnerApprovedJoins(ctx)
		if restricted.listRefusals.Load() != 1 {
			t.Fatalf("listRefusals = %d, want 1", restricted.listRefusals.Load())
		}

		if err := svc.Sync(ctx); err != nil {
			t.Fatalf("genesis Sync under require: %v", err)
		}
		if svc.Status().State != Member {
			t.Fatalf("status after genesis = %+v, want Member", svc.Status())
		}
	})

	t.Run("request", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			relay := &rosterRelay{}
			join := &joinMemoryRelay{requests: map[string]JoinRequest{}}
			root := newRosterTestService(t, rosterKey(22), relay, &rosterMemoryStore{})
			root.cfg.JoinRemote = join
			if err := root.Sync(ctx); err != nil {
				t.Fatalf("root genesis Sync: %v", err)
			}

			peer := newRosterTestService(t, rosterKey(23), relay, &rosterMemoryStore{})
			restricted := &enrollmentOnlyJoinRelay{
				base:     join,
				approved: func() bool { return isActiveOnRosterRelay(relay, peer.id) },
			}
			peer.cfg.JoinRemote = restricted
			if err := peer.Sync(ctx); err != nil {
				t.Fatalf("peer initial Sync: %v", err)
			}
			if peer.Status().State != NotMember {
				t.Fatalf("peer initial state = %q, want NotMember", peer.Status().State)
			}

			req, err := peer.RequestJoin(ctx, "second machine")
			if err != nil {
				t.Fatalf("peer RequestJoin under require: %v", err)
			}
			peer.processOwnerApprovedJoins(ctx)
			if restricted.listRefusals.Load() != 1 {
				t.Fatalf("listRefusals = %d, want 1", restricted.listRefusals.Load())
			}

			done := safego.Go(zerolog.Nop(), func() { peer.Run(ctx) })
			code, err := root.BeginJoin(ctx, req.ID)
			if err != nil {
				t.Fatalf("root BeginJoin: %v", err)
			}
			synctest.Wait()
			time.Sleep(2 * time.Second)

			state, err := peer.JoinStatus(ctx, req.ID)
			if err != nil {
				t.Fatalf("peer JoinStatus: %v", err)
			}
			if len(code) != 6 || state.Code != code {
				t.Fatalf("SAS code mismatch: approver=%q requester=%q", code, state.Code)
			}

			if err := root.ConfirmJoin(ctx, req.ID, ""); err != nil {
				t.Fatalf("root ConfirmJoin: %v", err)
			}
			if err := peer.Sync(ctx); err != nil {
				t.Fatalf("peer final Sync: %v", err)
			}
			if peer.Status().State != Member {
				t.Fatalf("peer state after approval = %q, want Member", peer.Status().State)
			}
			cancel()
			<-done
		})
	})

	t.Run("recover", func(t *testing.T) {
		ctx := context.Background()
		relay := &rosterRelay{}
		join := &joinMemoryRelay{requests: map[string]JoinRequest{}}
		root := newRosterTestService(t, rosterKey(24), relay, &rosterMemoryStore{})
		recoveryKey := rosterKey(25)
		if err := root.SetRecoveryKey(ctx, recoveryKey.Public().(ed25519.PublicKey)); err != nil {
			t.Fatalf("root SetRecoveryKey: %v", err)
		}

		fresh := newRosterTestService(t, rosterKey(26), relay, &rosterMemoryStore{})
		fresh.cfg.DaemonID = "recovered-daemon"
		restricted := &enrollmentOnlyJoinRelay{
			base:     join,
			approved: func() bool { return isActiveOnRosterRelay(relay, fresh.id) },
		}
		fresh.cfg.JoinRemote = restricted

		fresh.processOwnerApprovedJoins(ctx)
		if restricted.listRefusals.Load() != 1 {
			t.Fatalf("listRefusals = %d, want 1", restricted.listRefusals.Load())
		}

		raw, err := fresh.PrepareRecoveryAdd(ctx, "replacement")
		if err != nil {
			t.Fatalf("fresh PrepareRecoveryAdd under require: %v", err)
		}
		rec := core.Record{Entry: raw, Signature: ed25519.Sign(recoveryKey, raw)}
		if err := fresh.SubmitRecoveryAdd(ctx, rec); err != nil {
			t.Fatalf("fresh SubmitRecoveryAdd under require: %v", err)
		}
		if fresh.Status().State != Member {
			t.Fatalf("fresh state after recovery = %q, want Member", fresh.Status().State)
		}
	})
}
