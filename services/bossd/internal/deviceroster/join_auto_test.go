package deviceroster

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
)

// cancelingJoinRelay mirrors bosso: creating a request cancels the device's
// earlier ones, and a deny cancels the request.
type cancelingJoinRelay struct {
	*joinMemoryRelay
	creates int
}

func (r *cancelingJoinRelay) Create(ctx context.Context, payload string) (JoinRequest, error) {
	p, err := core.DecodeJoinPayload(payload)
	if err != nil {
		return JoinRequest{}, err
	}
	r.mu.Lock()
	r.creates++
	for id, v := range r.requests {
		if q, e := core.DecodeJoinPayload(v.Payload); e == nil && bytes.Equal(q.SigningPub, p.SigningPub) && v.State != "completed" {
			v.State = "canceled"
			r.requests[id] = v
		}
	}
	r.mu.Unlock()
	return r.joinMemoryRelay.Create(ctx, payload)
}

func (r *cancelingJoinRelay) Respond(ctx context.Context, id string, step JoinStep) (JoinRequest, error) {
	if step.Kind == "deny" {
		r.mu.Lock()
		defer r.mu.Unlock()
		v := r.requests[id]
		v.State = "canceled"
		r.requests[id] = v
		return v, nil
	}
	return r.joinMemoryRelay.Respond(ctx, id, step)
}

func (r *cancelingJoinRelay) openFor(pub []byte) []JoinRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	var open []JoinRequest
	for _, v := range r.requests {
		p, err := core.DecodeJoinPayload(v.Payload)
		if err == nil && bytes.Equal(p.SigningPub, pub) && v.State != "canceled" && v.State != "completed" && v.State != "expired" {
			open = append(open, v)
		}
	}
	return open
}

func autoJoinServices(t *testing.T) (*Service, *Service, *cancelingJoinRelay, *rosterRelay) {
	t.Helper()
	ctx := context.Background()
	relay := &rosterRelay{}
	join := &cancelingJoinRelay{joinMemoryRelay: &joinMemoryRelay{requests: map[string]JoinRequest{}}}
	root := newRosterTestService(t, rosterKey(31), relay, &rosterMemoryStore{})
	root.cfg.JoinRemote = join
	if err := root.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	peer := newRosterTestService(t, rosterKey(32), relay, &rosterMemoryStore{})
	peer.cfg.JoinRemote = join
	peer.cfg.JoinLabel = "second machine"
	if err := peer.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	return root, peer, join, relay
}

func TestNonMemberRequestsJoinByItselfOnce(t *testing.T) {
	ctx := context.Background()
	_, peer, join, _ := autoJoinServices(t)
	if got := peer.ApprovalWait(); got.State != ApprovalWaiting || got.RequestID != "" {
		t.Fatalf("before request: wait = %+v, want waiting without a request", got)
	}

	peer.ensureJoinRequest(ctx)
	peer.ensureJoinRequest(ctx)
	peer.pollJoins(ctx)
	peer.ensureJoinRequest(ctx)

	if join.creates != 1 {
		t.Fatalf("creates = %d, want exactly 1", join.creates)
	}
	open := join.openFor(peer.cfg.IdentityKey[32:])
	if len(open) != 1 {
		t.Fatalf("open requests = %d, want 1", len(open))
	}
	wait := peer.ApprovalWait()
	if wait.State != ApprovalWaiting || wait.RequestID != open[0].ID || wait.Code != "" {
		t.Fatalf("wait = %+v, want waiting on %s without a code", wait, open[0].ID)
	}
	p, err := core.DecodeJoinPayload(open[0].Payload)
	if err != nil || p.Label != "second machine" || p.DeviceKind != core.DeviceKindDaemon {
		t.Fatalf("payload = %+v, %v", p, err)
	}

	explicit, err := peer.RequestJoin(ctx, "ignored")
	if err != nil || explicit.ID != open[0].ID || join.creates != 1 {
		t.Fatalf("explicit request = %s, %v (creates %d), want the open request reused", explicit.ID, err, join.creates)
	}
}

func TestRestartedDaemonLeavesOnePendingRequest(t *testing.T) {
	ctx := context.Background()
	_, peer, join, relay := autoJoinServices(t)
	peer.ensureJoinRequest(ctx)
	first := peer.ApprovalWait().RequestID

	restarted := newRosterTestService(t, rosterKey(32), relay, &rosterMemoryStore{})
	restarted.cfg.JoinRemote = join
	if err := restarted.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	restarted.ensureJoinRequest(ctx)

	open := join.openFor(restarted.cfg.IdentityKey[32:])
	if len(open) != 1 || open[0].ID == first || open[0].ID != restarted.ApprovalWait().RequestID {
		t.Fatalf("open = %+v, want only the restarted daemon's request (first %s)", open, first)
	}
}

func TestPendingJoinShowsCodeThenApprovalMakesMember(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		root, peer, _, _ := autoJoinServices(t)
		peer.ensureJoinRequest(ctx)
		id := peer.ApprovalWait().RequestID

		if joins, err := peer.ListJoins(ctx); err != nil || len(joins) != 0 {
			t.Fatalf("peer ListJoins = %d, %v; its own request must not be offered for approval", len(joins), err)
		}
		if joins, err := root.ListJoins(ctx); err != nil || len(joins) != 1 || joins[0].ID != id {
			t.Fatalf("root ListJoins = %+v, %v; want the peer's request", joins, err)
		}

		done := make(chan struct{})
		go func() {
			defer close(done)
			for ctx.Err() == nil && peer.ApprovalWait().Code == "" {
				peer.pollJoins(ctx)
				time.Sleep(10 * time.Millisecond)
			}
		}()
		code, err := root.BeginJoin(ctx, id)
		if err != nil {
			t.Fatalf("BeginJoin: %v", err)
		}
		<-done
		wait := peer.ApprovalWait()
		if wait.Code != code || !strings.Contains(wait.Message(), code) {
			t.Fatalf("wait = %+v (%q), want approver code %s", wait, wait.Message(), code)
		}

		if err := root.ConfirmJoin(ctx, id, ""); err != nil {
			t.Fatalf("ConfirmJoin: %v", err)
		}
		peer.pollJoins(ctx)
		if peer.Status().State != Member {
			t.Fatalf("peer state = %q, want member", peer.Status().State)
		}
		if got := peer.ApprovalWait(); got != (ApprovalWait{}) || got.Message() != "" {
			t.Fatalf("member wait = %+v, want none", got)
		}
	})
}

func TestDeclinedJoinIsNotRequestedAgainAutomatically(t *testing.T) {
	ctx := context.Background()
	root, peer, join, _ := autoJoinServices(t)
	peer.ensureJoinRequest(ctx)
	id := peer.ApprovalWait().RequestID

	if err := root.DenyJoin(ctx, id); err != nil {
		t.Fatal(err)
	}
	peer.pollJoins(ctx)
	peer.ensureJoinRequest(ctx)

	if got := peer.ApprovalWait(); got.State != ApprovalDeclined || got.RequestID != id {
		t.Fatalf("wait = %+v, want declined %s", got, id)
	}
	if join.creates != 1 || len(join.openFor(peer.cfg.IdentityKey[32:])) != 0 {
		t.Fatalf("creates = %d, want no automatic re-request after a decline", join.creates)
	}

	again, err := peer.RequestJoin(ctx, "second machine")
	if err != nil || again.ID == id {
		t.Fatalf("explicit request after decline = %s, %v", again.ID, err)
	}
	if got := peer.ApprovalWait(); got.State != ApprovalWaiting || got.RequestID != again.ID {
		t.Fatalf("wait after explicit request = %+v", got)
	}
}

func TestRevokedDaemonDoesNotRequestJoin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		root, peer, join, _ := autoJoinServices(t)
		peer.ensureJoinRequest(ctx)
		id := peer.ApprovalWait().RequestID
		code := make(chan error, 1)
		go func() {
			_, err := root.BeginJoin(ctx, id)
			code <- err
		}()
		for peer.ApprovalWait().Code == "" {
			peer.pollJoins(ctx)
			time.Sleep(10 * time.Millisecond)
		}
		if err := <-code; err != nil {
			t.Fatal(err)
		}
		if err := root.ConfirmJoin(ctx, id, ""); err != nil {
			t.Fatal(err)
		}
		if err := root.SignRevoke(ctx, peer.id); err != nil {
			t.Fatal(err)
		}
		if err := peer.Sync(ctx); err != nil {
			t.Fatal(err)
		}
		peer.ensureJoinRequest(ctx)

		if got := peer.ApprovalWait(); got.State != ApprovalRevoked {
			t.Fatalf("wait = %+v, want revoked", got)
		}
		if join.creates != 1 {
			t.Fatalf("creates = %d, want no request for a revoked identity", join.creates)
		}
		if _, err := peer.RequestJoin(ctx, "again"); !errors.Is(err, ErrRevoked) {
			t.Fatalf("explicit request for revoked identity: %v, want ErrRevoked", err)
		}
	})
}

func TestIsDeviceNotApproved(t *testing.T) {
	refusal := connect.NewError(connect.CodePermissionDenied, errors.New("verified roster device required"))
	detail, err := connect.NewErrorDetail(&errdetails.ErrorInfo{Reason: "DEVICE_NOT_APPROVED", Domain: "bossanova.dev"})
	if err != nil {
		t.Fatal(err)
	}
	refusal.AddDetail(detail)
	if !IsDeviceNotApproved(refusal) || !IsDeviceNotApproved(errors.Join(errors.New("stream"), refusal)) {
		t.Fatal("refusal with DEVICE_NOT_APPROVED detail not recognised")
	}
	if IsDeviceNotApproved(connect.NewError(connect.CodePermissionDenied, errors.New("other"))) || IsDeviceNotApproved(errors.New("plain")) {
		t.Fatal("refusal without the detail recognised")
	}
}
