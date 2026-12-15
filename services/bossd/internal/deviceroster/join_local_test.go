package deviceroster

import (
	"bytes"
	"context"
	"errors"
	"testing"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
)

// localAppJoin queues a Mac-app join request on the relay and counts the
// browser registrations a daemon makes for it.
func localAppJoin(t *testing.T, svc *Service, relay *joinMemoryRelay) (core.JoinPayload, JoinRequest, *int) {
	t.Helper()
	payload, request := browserJoin(t, relay)
	calls := 0
	svc.cfg.RegisterBrowser = func(_ context.Context, got core.JoinPayload) (BrowserRegistration, error) {
		calls++
		return BrowserRegistration{ID: "mac-app-registry", SigningPub: got.SigningPub, SealingPub: got.SealingPub}, nil
	}
	return payload, request, &calls
}

func TestApproveLocalJoinAdmitsMacAppWithoutComparison_DeviceRoster_AC302101(t *testing.T) {
	root, _, relay := joinServices(t)
	payload, request, calls := localAppJoin(t, root, relay)

	if err := root.ApproveLocalJoin(t.Context(), request.ID, request.Payload); err != nil {
		t.Fatal(err)
	}
	current, err := relay.Get(t.Context(), request.ID)
	if err != nil || current.State != "completed" {
		t.Fatalf("local approval did not complete the request: %+v %v", current, err)
	}
	if len(current.Commit) != 0 || len(current.ApproverNonce) != 0 {
		t.Fatal("local approval ran a code comparison")
	}
	if *calls != 1 {
		t.Fatalf("registration calls = %d", *calls)
	}
	approval, err := root.Get(t.Context(), "mac-app-registry")
	if err != nil || !bytes.Equal(approval.SigningPublicKey, payload.SigningPub) || !bytes.Equal(approval.PublicKey, payload.SealingPub) {
		t.Fatalf("roster does not list the Mac app's keys: %+v %v", approval, err)
	}
}

func TestApproveLocalJoinRefusesUntrustedDaemon_DeviceRoster_AC302102(t *testing.T) {
	_, peer, relay := joinServices(t)
	if peer.Status().State == Member {
		t.Fatal("fixture peer is already trusted")
	}
	_, request, calls := localAppJoin(t, peer, relay)

	err := peer.ApproveLocalJoin(t.Context(), request.ID, request.Payload)
	if !errors.Is(err, ErrNotMember) {
		t.Fatalf("untrusted daemon approved or failed for another reason: %v", err)
	}
	if *calls != 0 {
		t.Fatal("untrusted daemon registered a browser")
	}
	current, err := relay.Get(t.Context(), request.ID)
	if err != nil || current.State != "pending" {
		t.Fatalf("untrusted daemon touched the request: %+v %v", current, err)
	}
}

func TestApproveLocalJoinRefusesRequestsItCannotVouchFor_DeviceRoster_AC302102(t *testing.T) {
	cases := map[string]func(*joinMemoryRelay, *JoinRequest, *string){
		"different payload": func(_ *joinMemoryRelay, _ *JoinRequest, payload *string) { *payload += "x" },
		"empty payload":     func(_ *joinMemoryRelay, _ *JoinRequest, payload *string) { *payload = "" },
		"another user": func(relay *joinMemoryRelay, request *JoinRequest, _ *string) {
			request.IsOtherUser = true
			relay.requests[request.ID] = *request
		},
		"claimed by another approver": func(relay *joinMemoryRelay, request *JoinRequest, _ *string) {
			request.State = "committed"
			relay.requests[request.ID] = *request
		},
		"expired": func(relay *joinMemoryRelay, request *JoinRequest, _ *string) {
			request.State = "expired"
			relay.requests[request.ID] = *request
		},
	}
	for name, tamper := range cases {
		t.Run(name, func(t *testing.T) {
			root, _, relay := joinServices(t)
			payload, request, calls := localAppJoin(t, root, relay)
			sent := request.Payload
			tamper(relay, &request, &sent)
			if err := root.ApproveLocalJoin(t.Context(), request.ID, sent); err == nil {
				t.Fatal("local approval admitted a request it cannot vouch for")
			}
			if *calls != 0 {
				t.Fatal("refused request registered a browser")
			}
			id, _ := core.DeviceID(payload.SigningPub)
			if _, err := root.Get(t.Context(), id); err == nil {
				t.Fatal("refused request signed an add")
			}
		})
	}
}

func TestApproveLocalJoinRefusesNonAppDevices_DeviceRoster_AC302102(t *testing.T) {
	root, peer, _ := joinServices(t)
	request, err := peer.RequestJoin(t.Context(), "second machine")
	if err != nil {
		t.Fatal(err)
	}
	if err = root.ApproveLocalJoin(t.Context(), request.ID, request.Payload); !errors.Is(err, ErrJoin) {
		t.Fatalf("local approval admitted a daemon: %v", err)
	}
	if err = peer.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if peer.Status().State == Member {
		t.Fatal("daemon joined without comparing codes")
	}
}
