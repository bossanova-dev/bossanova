package main

import (
	"context"

	"github.com/recurser/bossd/api/upstream"
)

// sessionChanges yields the ID of each session that changes in a way a list or a
// chat shows, from the same events the cloud gets.
func (w *daemonWiring) sessionChanges(ctx context.Context) <-chan string {
	return changedSessions(ctx, w.streamBus.Subscribe(ctx))
}

func changedSessions(ctx context.Context, events <-chan upstream.StreamEvent) <-chan string {
	ids := make(chan string)
	go func() {
		defer close(ids)
		for event := range events {
			id := changedSession(event)
			if id == "" {
				continue
			}
			select {
			case ids <- id:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ids
}

func changedSession(event upstream.StreamEvent) string {
	switch {
	case event.Session != nil:
		return event.Session.Session.GetId()
	case event.Chat != nil:
		return event.Chat.Chat.GetSessionId()
	case event.Status != nil:
		return event.Status.Status.GetSessionId()
	default:
		return ""
	}
}
