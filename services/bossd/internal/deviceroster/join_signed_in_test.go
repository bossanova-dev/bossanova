package deviceroster

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
)

// waitingBrowser puts a browser's request to join on the relay.
func waitingBrowser(t *testing.T, join *joinMemoryRelay, id string, seed byte, change func(*JoinRequest)) string {
	t.Helper()
	pub := ed25519.PublicKey(rosterKey(seed)[ed25519.SeedSize:])
	payload, err := core.EncodeJoinPayload(core.JoinPayload{RequestID: id, DeviceKind: core.DeviceKindBrowser, SigningPub: pub, SealingPub: bytes.Repeat([]byte{seed}, 32), Label: id})
	if err != nil {
		t.Fatal(err)
	}
	req := JoinRequest{ID: id, Payload: payload, State: "pending", RequesterUserID: "user", IsSignedIn: true, ExpiresAt: time.Now().Add(time.Minute)}
	if change != nil {
		change(&req)
	}
	join.requests[id] = req
	deviceID, err := core.DeviceID(pub)
	if err != nil {
		t.Fatal(err)
	}
	return deviceID
}

func letInService(t *testing.T) (*Service, *rosterRelay, *joinMemoryRelay) {
	t.Helper()
	relay := &rosterRelay{}
	join := &joinMemoryRelay{requests: map[string]JoinRequest{}}
	s := newRosterTestService(t, rosterKey(1), relay, &rosterMemoryStore{})
	s.cfg.JoinRemote = join
	s.cfg.RegisterBrowser = func(_ context.Context, p core.JoinPayload) (BrowserRegistration, error) {
		return BrowserRegistration{ID: "cloud-" + p.RequestID, SigningPub: p.SigningPub, SealingPub: p.SealingPub}, nil
	}
	if err := s.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s, relay, join
}

func policyBy(t *testing.T, s *Service, revision uint64, letsIn bool) *core.SignedNewDevicePolicy {
	t.Helper()
	p, err := core.SignNewDevicePolicy(core.NewDevicePolicy{UserScope: "user", Revision: revision, LetsIn: letsIn, SignerDeviceID: s.id}, s.cfg.IdentityKey)
	if err != nil {
		t.Fatal(err)
	}
	return &p
}

func TestLetsInOnlyDevicesItsOwnerSignedInOn_DeviceRoster_AC560802(t *testing.T) {
	s, _, join := letInService(t)
	mine := waitingBrowser(t, join, "mine", 11, nil)
	others := map[string]string{
		"an API token's": waitingBrowser(t, join, "token", 12, func(r *JoinRequest) { r.IsSignedIn = false }),
		"a teammate's":   waitingBrowser(t, join, "teammate", 13, func(r *JoinRequest) { r.IsOtherUser = true }),
		"another user's": waitingBrowser(t, join, "stranger", 14, func(r *JoinRequest) { r.RequesterUserID = "someone" }),
		"an expired one": waitingBrowser(t, join, "expired", 15, func(r *JoinRequest) { r.ExpiresAt = time.Now().Add(-time.Second) }),
		"a hosted agent's": waitingBrowser(t, join, "hosted", 16, func(r *JoinRequest) {
			payload, err := core.EncodeJoinPayload(core.JoinPayload{RequestID: "hosted", DeviceKind: core.DeviceKindHostedService, SigningPub: ed25519.PublicKey(rosterKey(16)[ed25519.SeedSize:]), SealingPub: bytes.Repeat([]byte{16}, 32), Label: "hosted"})
			if err != nil {
				t.Fatal(err)
			}
			r.Payload = payload
		}),
	}

	s.processJoins(t.Context())

	if !s.isActiveDevice(mine) || !slices.Equal(join.letIn, []string{"mine"}) {
		t.Errorf("the owner's browser: active %v, let in %q", s.isActiveDevice(mine), join.letIn)
	}
	for whose, id := range others {
		if s.isActiveDevice(id) {
			t.Errorf("%s device was let in", whose)
		}
	}
}

func TestTurningItOffHoldsAgainstTheCloud_DeviceRoster_AC560803(t *testing.T) {
	s, relay, join := letInService(t)
	relay.policy = policyBy(t, s, 2, false)
	off := waitingBrowser(t, join, "off", 11, nil)
	s.processJoins(t.Context())
	if s.isActiveDevice(off) {
		t.Fatal("let in a device while it was turned off")
	}

	forged := policyBy(t, s, 3, false)
	forged.LetsIn = true
	for name, sent := range map[string]*core.SignedNewDevicePolicy{"nothing": nil, "an older policy": policyBy(t, s, 1, true), "a policy no device signed": forged} {
		relay.policy = sent
		s.processJoins(t.Context())
		if s.isActiveDevice(off) {
			t.Fatalf("let in a device after the cloud sent %s", name)
		}
	}

	relay.policy = policyBy(t, s, 3, true)
	s.processJoins(t.Context())
	if !s.isActiveDevice(off) {
		t.Fatal("did not let the device in after it was turned on again")
	}
}

func TestAsksAPersonOnlyWhenNoComputerLetTheDeviceIn_DeviceRoster_AC560805(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _, join := letInService(t)
		waitingBrowser(t, join, "mine", 11, nil)
		waitingBrowser(t, join, "token", 12, func(r *JoinRequest) { r.IsSignedIn = false })
		listed := func() []string {
			joins, err := s.ListJoins(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			ids := []string{}
			for _, j := range joins {
				ids = append(ids, j.ID)
			}
			slices.Sort(ids)
			return ids
		}
		if ids := listed(); !slices.Equal(ids, []string{"token"}) {
			t.Errorf("listed at once = %q, want only the one that nothing lets in", ids)
		}
		time.Sleep(letInWait)
		if ids := listed(); !slices.Equal(ids, []string{"mine", "token"}) {
			t.Errorf("listed after the wait = %q, want both", ids)
		}
	})
}
