package testharness

import (
	"context"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
)

// WaitForSessionState polls until sessionID reaches want or timeout elapses.
func (h *Harness) WaitForSessionState(t *testing.T, sessionID string, want pb.SessionState, timeout time.Duration) {
	t.Helper()
	h.WaitForSession(t, sessionID, want.String(), timeout, func(sess *models.Session) bool {
		return pb.SessionState(safeInt32(int(sess.State))) == want
	})
}

// WaitForSession polls until isReady says yes of sessionID or timeout elapses.
// want names what is waited for.
func (h *Harness) WaitForSession(t *testing.T, sessionID, want string, timeout time.Duration, isReady func(*models.Session) bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		sess, err := h.Sessions.Get(context.Background(), sessionID)
		if err != nil {
			t.Fatalf("WaitForSession: get session: %v", err)
		}
		if isReady(sess) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("WaitForSession: session %s in state %v, want %s", sessionID, pb.SessionState(safeInt32(int(sess.State))), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
