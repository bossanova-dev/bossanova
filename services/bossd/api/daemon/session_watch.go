package server

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// sessionWatchGap is the least time between two responses. One step of an agent
// changes its chat and its session several times over, and each response makes
// every open client read again.
const sessionWatchGap = 200 * time.Millisecond

var (
	errStopping       = errors.New("bossd is stopping")
	errNoSessionWatch = errors.New("this bossd does not report session changes")
)

// sessionWatch is what the open watches of a server share.
type sessionWatch struct {
	changes func(context.Context) <-chan string
	// stopping ends as Shutdown starts. An open watch would otherwise hold
	// Shutdown for as long as its client listens.
	stopping context.Context
	stop     context.CancelFunc
}

func newSessionWatch(changes func(context.Context) <-chan string) sessionWatch {
	stopping, stop := context.WithCancel(context.Background())
	return sessionWatch{changes: changes, stopping: stopping, stop: stop}
}

func (w sessionWatch) end() {
	if w.stop != nil {
		w.stop()
	}
}

// WatchSessions names the sessions that change for as long as the client listens.
func (s *Server) WatchSessions(ctx context.Context, _ *connect.Request[pb.WatchSessionsRequest], stream *connect.ServerStream[pb.WatchSessionsResponse]) error {
	if s.sessionWatch.changes == nil {
		return connect.NewError(connect.CodeUnimplemented, errNoSessionWatch)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	changes := s.sessionWatch.changes(ctx)
	if err := stream.Send(&pb.WatchSessionsResponse{}); err != nil {
		return err
	}
	changed := map[string]struct{}{}
	var send <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.sessionWatch.stopping.Done():
			return connect.NewError(connect.CodeUnavailable, errStopping)
		case id, ok := <-changes:
			if !ok {
				return connect.NewError(connect.CodeUnavailable, errStopping)
			}
			changed[id] = struct{}{}
			if send == nil {
				send = time.After(sessionWatchGap)
			}
		case <-send:
			if err := stream.Send(&pb.WatchSessionsResponse{SessionIds: slices.Sorted(maps.Keys(changed))}); err != nil {
				return err
			}
			clear(changed)
			send = nil
		}
	}
}
