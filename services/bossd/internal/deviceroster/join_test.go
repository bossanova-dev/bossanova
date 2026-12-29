package deviceroster

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/rs/zerolog"
)

type joinMemoryRelay struct {
	mu       sync.Mutex
	requests map[string]JoinRequest
	letIn    []string
}

func (r *joinMemoryRelay) Create(_ context.Context, payload string) (JoinRequest, error) {
	p, e := core.DecodeJoinPayload(payload)
	if e != nil {
		return JoinRequest{}, e
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	v := JoinRequest{ID: p.RequestID, Payload: payload, DaemonID: "joining-daemon", State: "pending", ExpiresAt: time.Now().Add(time.Minute)}
	r.requests[v.ID] = v
	return v, nil
}
func (r *joinMemoryRelay) List(context.Context) ([]JoinRequest, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []JoinRequest
	for _, v := range r.requests {
		out = append(out, v)
	}
	return out, nil
}
func (r *joinMemoryRelay) Get(_ context.Context, id string) (JoinRequest, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.requests[id]
	if !ok {
		return v, errors.New("missing")
	}
	return v, nil
}
func (r *joinMemoryRelay) Respond(_ context.Context, id string, step JoinStep) (JoinRequest, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v := r.requests[id]
	switch step.Kind {
	case "commit":
		v.Commit = bytes.Clone(step.Value)
		v.ApproverSigningPub = bytes.Clone(step.SigningPub)
		v.State = "committed"
	case "requester":
		v.RequesterNonce = bytes.Clone(step.Value)
	case "approver":
		v.ApproverNonce = bytes.Clone(step.Value)
		v.State = "revealed"
	}
	r.requests[id] = v
	return v, nil
}
func (r *joinMemoryRelay) Complete(_ context.Context, id string, isLetInBySignIn bool) (JoinRequest, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v := r.requests[id]
	v.State = "completed"
	if isLetInBySignIn {
		r.letIn = append(r.letIn, id)
	}
	r.requests[id] = v
	return v, nil
}

func joinServices(t *testing.T) (*Service, *Service, *joinMemoryRelay) {
	t.Helper()
	relay := &rosterRelay{}
	root := newRosterTestService(t, rosterKey(1), relay, &rosterMemoryStore{})
	peer := newRosterTestService(t, rosterKey(2), relay, &rosterMemoryStore{})
	join := &joinMemoryRelay{requests: map[string]JoinRequest{}}
	root.cfg.JoinRemote = join
	peer.cfg.JoinRemote = join
	if e := root.Sync(context.Background()); e != nil {
		t.Fatal(e)
	}
	if e := peer.Sync(context.Background()); e != nil {
		t.Fatal(e)
	}
	return root, peer, join
}

func TestDeviceJoinScannedPayload_DeviceRoster_AC284902(t *testing.T) {
	root, peer, _ := joinServices(t)
	ctx := context.Background()
	req, e := peer.RequestJoin(ctx, "second machine")
	if e != nil {
		t.Fatal(e)
	}
	if e = root.ConfirmJoin(ctx, req.ID, req.Payload+"x"); e == nil {
		t.Fatal("mismatched scan approved")
	}
	if e = root.ConfirmJoin(ctx, req.ID, ""); e == nil {
		t.Fatal("unconfirmed SAS approved")
	}
	if e = root.ConfirmJoin(ctx, req.ID, req.Payload); e != nil {
		t.Fatal(e)
	}
	if e = peer.Sync(ctx); e != nil {
		t.Fatal(e)
	}
	if peer.Status().State != Member {
		t.Fatal("scanned device not added")
	}
}

func TestDeviceJoinSASRequiresConfirmation_DeviceRoster_AC284903(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root, peer, _ := joinServices(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		req, e := peer.RequestJoin(ctx, "second machine")
		if e != nil {
			t.Fatal(e)
		}
		done := safego.Go(zerolog.Nop(), func() { peer.Run(ctx) })
		code, e := root.BeginJoin(ctx, req.ID)
		if e != nil {
			t.Fatal(e)
		}
		synctest.Wait()
		time.Sleep(2 * time.Second)
		state, e := peer.JoinStatus(ctx, req.ID)
		if e != nil {
			t.Fatal(e)
		}
		if len(code) != 6 || state.Code != code {
			t.Fatalf("different codes: %q %q", code, state.Code)
		}
		if peer.Status().State == Member {
			t.Fatal("added before confirmation")
		}
		if e = root.ConfirmJoin(ctx, req.ID, ""); e != nil {
			t.Fatal(e)
		}
		if e = peer.Sync(ctx); e != nil {
			t.Fatal(e)
		}
		if peer.Status().State != Member {
			t.Fatal("confirmed device not added")
		}
		cancel()
		<-done
	})
}

func TestDeviceJoinRejectsChangedPayload(t *testing.T) {
	root, peer, remote := joinServices(t)
	ctx := context.Background()
	req, e := peer.RequestJoin(ctx, "peer")
	if e != nil {
		t.Fatal(e)
	}
	remote.mu.Lock()
	v := remote.requests[req.ID]
	p, _ := core.DecodeJoinPayload(v.Payload)
	p.Label = "injected"
	v.Payload, _ = core.EncodeJoinPayload(p)
	remote.requests[req.ID] = v
	remote.mu.Unlock()
	if _, e = peer.JoinStatus(ctx, req.ID); e == nil {
		t.Fatal("relay payload alteration accepted")
	}
	if e = root.ConfirmJoin(ctx, req.ID, req.Payload); e == nil {
		t.Fatal("scan alteration accepted")
	}
}

func TestDeviceJoinCommitCannotChangeAfterNonce(t *testing.T) {
	root, peer, remote := joinServices(t)
	ctx := context.Background()
	req, err := peer.RequestJoin(ctx, "peer")
	if err != nil {
		t.Fatal(err)
	}
	nonce := bytes.Repeat([]byte{3}, core.NonceSize)
	commit, _ := core.Commit(nonce)
	_, err = remote.Respond(ctx, req.ID, JoinStep{Kind: "commit", Value: commit[:], SigningPub: root.cfg.IdentityKey[32:]})
	if err != nil {
		t.Fatal(err)
	}
	if err = peer.advanceJoin(ctx, req.ID); err != nil {
		t.Fatal(err)
	}
	nonce = bytes.Repeat([]byte{4}, core.NonceSize)
	commit, _ = core.Commit(nonce)
	_, _ = remote.Respond(ctx, req.ID, JoinStep{Kind: "commit", Value: commit[:], SigningPub: root.cfg.IdentityKey[32:]})
	_, _ = remote.Respond(ctx, req.ID, JoinStep{Kind: "approver", Value: nonce})
	if err = peer.advanceJoin(ctx, req.ID); err == nil {
		t.Fatal("changed commitment accepted after requester nonce")
	}
	state, err := peer.JoinStatus(ctx, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if state.Code != "" {
		t.Fatal("code exposed for altered commitment")
	}
}

func TestDeviceJoinApprovalTimesOutWithoutNonce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root, peer, _ := joinServices(t)
		req, err := peer.RequestJoin(context.Background(), "peer")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = root.BeginJoin(context.Background(), req.ID); err == nil {
			t.Fatal("missing requester nonce did not time out")
		}
		if err = root.ConfirmJoin(context.Background(), req.ID, ""); err == nil {
			t.Fatal("timed out exchange approved")
		}
		if err = peer.Sync(context.Background()); err != nil {
			t.Fatal(err)
		}
		if peer.Status().State == Member {
			t.Fatal("timed out device added")
		}
	})
}

func TestDeviceJoinHostedServiceRequiresPinnedPayload(t *testing.T) {
	root, _, remote := joinServices(t)
	ctx := context.Background()
	gwKey := rosterKey(99)
	gwPub := gwKey.Public().(ed25519.PublicKey)
	gwSeal := bytes.Repeat([]byte{0x5a}, core.SealingKeySize)
	payload, err := core.EncodeJoinPayload(core.JoinPayload{
		RequestID:  "req-gw-1",
		DeviceKind: core.DeviceKindHostedService,
		SigningPub: gwPub,
		SealingPub: gwSeal,
		Label:      "Bossanova hosted MCP gateway",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := remote.Create(ctx, payload); err != nil {
		t.Fatal(err)
	}
	if _, err := root.BeginJoin(ctx, "req-gw-1"); err == nil {
		t.Fatal("BeginJoin succeeded for hosted-service request")
	}
	if err := root.ConfirmJoin(ctx, "req-gw-1", ""); err == nil {
		t.Fatal("ConfirmJoin accepted unpinned hosted-service request")
	}
	swapped, err := core.EncodeJoinPayload(core.JoinPayload{
		RequestID:  "req-gw-1",
		DeviceKind: core.DeviceKindHostedService,
		SigningPub: rosterKey(100).Public().(ed25519.PublicKey),
		SealingPub: bytes.Repeat([]byte{0x6b}, core.SealingKeySize),
		Label:      "Attacker gateway",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := root.ConfirmJoin(ctx, "req-gw-1", swapped); err == nil {
		t.Fatal("ConfirmJoin accepted mismatched hosted-service payload")
	}
	if err := root.ConfirmJoin(ctx, "req-gw-1", payload); err != nil {
		t.Fatalf("ConfirmJoin hosted service with pinned payload: %v", err)
	}
	gwID, err := core.DeviceID(gwPub)
	if err != nil {
		t.Fatal(err)
	}
	roster, err := root.VerifiedRoster(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dev, ok := roster.Active(gwID)
	if !ok || dev.Kind != core.DeviceKindHostedService {
		t.Fatalf("hosted service after ConfirmJoin = (%+v, %v), want active hosted-service", dev, ok)
	}
}

func TestDeviceJoinSASRejectsRelaySwapToHostedService(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root, peer, remote := joinServices(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		req, err := peer.RequestJoin(ctx, "second machine")
		if err != nil {
			t.Fatal(err)
		}
		done := safego.Go(zerolog.Nop(), func() { peer.Run(ctx) })
		if _, err := root.BeginJoin(ctx, req.ID); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		attackerPub := rosterKey(101).Public().(ed25519.PublicKey)
		swapped, err := core.EncodeJoinPayload(core.JoinPayload{
			RequestID:  req.ID,
			DeviceKind: core.DeviceKindHostedService,
			SigningPub: attackerPub,
			SealingPub: bytes.Repeat([]byte{0x7c}, core.SealingKeySize),
			Label:      "Swapped gateway",
		})
		if err != nil {
			t.Fatal(err)
		}
		remote.mu.Lock()
		v := remote.requests[req.ID]
		v.Payload = swapped
		remote.requests[req.ID] = v
		remote.mu.Unlock()
		if err := root.ConfirmJoin(ctx, req.ID, ""); err == nil {
			t.Fatal("ConfirmJoin accepted relay swap to hosted-service payload during SAS approval")
		}
		attackerID, err := core.DeviceID(attackerPub)
		if err != nil {
			t.Fatal(err)
		}
		roster, err := root.VerifiedRoster(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := roster.Active(attackerID); ok {
			t.Fatal("swapped hosted-service key was added to roster")
		}
		cancel()
		<-done
	})
}
