package deviceroster

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestDeviceJoinApprovalDeadlinePrecedesExpiry_DeviceRoster_AC284903(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root, peer, remote := joinServices(t)
		req, err := peer.RequestJoin(context.Background(), "peer")
		if err != nil {
			t.Fatal(err)
		}
		remote.mu.Lock()
		live := remote.requests[req.ID]
		live.ExpiresAt = time.Now().Add(5 * time.Minute)
		remote.requests[req.ID] = live
		remote.mu.Unlock()
		_, err = root.BeginJoin(context.Background(), req.ID)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("missing requester nonce should hit the approval deadline before expiry: %v", err)
		}
		if err = peer.Sync(context.Background()); err != nil {
			t.Fatal(err)
		}
		if peer.Status().State == Member {
			t.Fatal("deadline admitted requester")
		}
	})
}
