package deviceroster

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"testing"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
)

func browserJoin(t *testing.T, relay *joinMemoryRelay) (core.JoinPayload, JoinRequest) {
	t.Helper()
	payload := core.JoinPayload{RequestID: "browser-join", DeviceKind: core.DeviceKindBrowser, Label: "Fresh browser", SigningPub: ed25519.PublicKey(rosterKey(3)[32:]), SealingPub: bytes.Repeat([]byte{4}, 32)}
	encoded, err := core.EncodeJoinPayload(payload)
	if err != nil {
		t.Fatal(err)
	}
	request, err := relay.Create(t.Context(), encoded)
	if err != nil {
		t.Fatal(err)
	}
	request.DaemonID = ""
	relay.requests[request.ID] = request
	return payload, request
}

func TestBrowserJoinRejectsUnboundRegistration(t *testing.T) {
	for _, failure := range []string{"missing", "empty-id", "signing-key", "sealing-key", "denied", "nonmember"} {
		t.Run(failure, func(t *testing.T) {
			root, peer, relay := joinServices(t)
			payload, request := browserJoin(t, relay)
			calls := 0
			register := func(context.Context, core.JoinPayload) (BrowserRegistration, error) {
				calls++
				registration := BrowserRegistration{ID: "registered-browser", SigningPub: payload.SigningPub, SealingPub: payload.SealingPub}
				switch failure {
				case "empty-id":
					registration.ID = ""
				case "signing-key":
					registration.SigningPub = bytes.Repeat([]byte{9}, 32)
				case "sealing-key":
					registration.SealingPub = bytes.Repeat([]byte{9}, 32)
				case "denied":
					return BrowserRegistration{}, errors.New("permission denied")
				}
				return registration, nil
			}
			if failure != "missing" {
				root.cfg.RegisterBrowser = register
			}
			if failure == "nonmember" {
				root = peer
				root.cfg.RegisterBrowser = register
			}
			if err := root.ConfirmJoin(t.Context(), request.ID, request.Payload); err == nil {
				t.Fatal("unbound browser approved")
			}
			if failure == "nonmember" && calls != 0 {
				t.Fatal("nonmember registered a browser")
			}
			current, err := relay.Get(t.Context(), request.ID)
			if err != nil || current.State == "completed" {
				t.Fatalf("failed registration completed join: %+v %v", current, err)
			}
			id, _ := core.DeviceID(payload.SigningPub)
			if _, err := root.Get(t.Context(), id); err == nil {
				t.Fatal("failed registration signed an add")
			}
		})
	}
}

func TestBrowserJoinBindsViewerRegistry_DeviceRoster_AC285702(t *testing.T) {
	root, _, relay := joinServices(t)
	payload, request := browserJoin(t, relay)
	const registryID = "b8e32318-2651-4c32-bbf4-7ac955729301"
	calls := 0
	root.cfg.RegisterBrowser = func(_ context.Context, got core.JoinPayload) (BrowserRegistration, error) {
		calls++
		if !bytes.Equal(got.SigningPub, payload.SigningPub) || !bytes.Equal(got.SealingPub, payload.SealingPub) {
			t.Fatal("registered substituted keys")
		}
		return BrowserRegistration{ID: registryID, SigningPub: got.SigningPub, SealingPub: got.SealingPub}, nil
	}
	if err := root.ConfirmJoin(t.Context(), request.ID, request.Payload); err != nil {
		t.Fatal(err)
	}
	approval, err := root.Get(t.Context(), registryID)
	if err != nil || !bytes.Equal(approval.PublicKey, payload.SealingPub) || !bytes.Equal(approval.SigningPublicKey, payload.SigningPub) {
		t.Fatalf("viewer registry UUID cannot resolve signed browser keys: %+v %v", approval, err)
	}
	if calls != 1 {
		t.Fatalf("registration calls = %d", calls)
	}
	id, err := core.DeviceID(payload.SigningPub)
	if err != nil {
		t.Fatal(err)
	}
	if err := root.SignRevoke(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	reader := CombineApprovals(root, &rosterLegacyReader{revoked: make(chan struct{})})
	if _, err := reader.Get(t.Context(), registryID); !errors.Is(err, ErrRevoked) {
		t.Fatalf("registry binding bypassed revocation: %v", err)
	}
}

func TestRevokeBrowserLocalOnlyPinDoesNotNeedCloud(t *testing.T) {
	for _, registered := range []bool{false, true} {
		t.Run(map[bool]string{false: "offline before registration", true: "registered"}[registered], func(t *testing.T) {
			relay := &rosterRelay{mutate: func([]core.Record, *core.Head) ([]core.Record, *core.Head) {
				t.Fatal("local-only revocation contacted the cloud")
				return nil, nil
			}}
			service := newRosterTestService(t, rosterKey(1), relay, &rosterMemoryStore{})
			if !registered {
				service.cfg.ResolveScope = func() Scope { return Scope{} }
			}
			if err := service.RevokeBrowser(t.Context(), "legacy-browser"); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestRevokeBrowserRosterGrantNeedsCloud(t *testing.T) {
	relay := &rosterRelay{}
	store := &rosterMemoryStore{}
	service := newRosterTestService(t, rosterKey(1), relay, store)
	if err := service.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	browser := rosterSubject()
	if err := service.SignAdd(t.Context(), browser); err != nil {
		t.Fatal(err)
	}
	relay.mutate = func([]core.Record, *core.Head) ([]core.Record, *core.Head) { return nil, nil }
	restarted := newRosterTestService(t, rosterKey(1), relay, store)
	if err := restarted.RevokeBrowser(t.Context(), browser.CloudID); err == nil {
		t.Fatal("roster grant reported revoked without a signed entry")
	}
	if len(relay.records) != 2 {
		t.Fatal("unavailable relay was mutated")
	}
}

func TestRevokeBrowserUnavailableOwnerRetainsKnownRosterGrant(t *testing.T) {
	relay := &rosterRelay{}
	service := newRosterTestService(t, rosterKey(1), relay, &rosterMemoryStore{})
	if err := service.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	browser := rosterSubject()
	if err := service.SignAdd(t.Context(), browser); err != nil {
		t.Fatal(err)
	}
	relay.mutate = func([]core.Record, *core.Head) ([]core.Record, *core.Head) {
		t.Fatal("unregistered owner contacted the cloud")
		return nil, nil
	}
	service.cfg.ResolveScope = func() Scope { return Scope{} }
	if err := service.RevokeBrowser(t.Context(), browser.CloudID); err == nil {
		t.Fatal("known roster grant was reported revoked without its owner")
	}
	service.cfg.ResolveScope = nil
	if _, err := service.Get(t.Context(), browser.CloudID); err != nil {
		t.Fatal(err)
	}
	if len(relay.records) != 2 {
		t.Fatal("unregistered owner mutated the roster")
	}
}
