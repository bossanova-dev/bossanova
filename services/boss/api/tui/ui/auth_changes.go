package ui

import (
	"context"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// SessionTokenUnrevokedMsg reports that a logout could not have the
// orchestrator revoke this machine's session token.
type SessionTokenUnrevokedMsg struct{}

type AuthChangeClient interface {
	NotifyAuthChange(context.Context, string) (*pb.NotifyAuthChangeResponse, error)
}

// AuthChangeQueue preserves the order in which local auth transitions finish
// when their best-effort daemon notifications run asynchronously. A stalled
// logout must reach bossd before a later login, or the stale logout can clear
// the daemon's newly refreshed credentials.
type AuthChangeQueue struct {
	mu                  sync.Mutex
	tail                <-chan struct{}
	NotificationTimeout time.Duration
}

const defaultAuthChangeNotificationTimeout = 5 * time.Second

func NewAuthChangeQueue() *AuthChangeQueue {
	done := make(chan struct{})
	close(done)
	return &AuthChangeQueue{
		tail:                done,
		NotificationTimeout: defaultAuthChangeNotificationTimeout,
	}
}

func (q *AuthChangeQueue) Notify(ctx context.Context, c AuthChangeClient, action string) tea.Cmd {
	if q == nil {
		return func() tea.Msg {
			if notifyAuthChange(ctx, c, action, defaultAuthChangeNotificationTimeout) {
				return SessionTokenUnrevokedMsg{}
			}
			return nil
		}
	}

	q.mu.Lock()
	previous := q.tail
	done := make(chan struct{})
	q.tail = done
	timeout := q.NotificationTimeout
	q.mu.Unlock()

	return func() tea.Msg {
		defer close(done)
		<-previous
		if notifyAuthChange(ctx, c, action, timeout) {
			return SessionTokenUnrevokedMsg{}
		}
		return nil
	}
}

// notifyAuthChange nudges the daemon. The one thing it reports back is a
// logout that left the session token unrevoked, which only the daemon knows.
//
// The daemon's post-login verdict is dropped: it is rendered by `boss login`,
// which owns the terminal at the moment of the login and can print a warning
// the operator will actually read (BOS-945).
func notifyAuthChange(ctx context.Context, c AuthChangeClient, action string, timeout time.Duration) (hasUnrevokedSessionToken bool) {
	notifyCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	resp, err := c.NotifyAuthChange(notifyCtx, action)
	return err == nil && resp.GetHasUnrevokedSessionToken()
}
