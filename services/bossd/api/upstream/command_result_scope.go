package upstream

import (
	"context"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type resultScopeKey struct{}

// sealedCommandKey marks a command that arrived sealed: only a sealing client
// can open a sealed result, so only its results seal their content.
type sealedCommandKey struct{}
type commandResultScope struct {
	repos  []string
	sealed bool
	stop   func() bool
}

// Bind the actual result, never the caller-supplied correlation ID: IDs can be
// reused while an earlier asynchronous command is still in flight.
func (c *StreamClient) bindResultScope(ctx context.Context, ev *pb.DaemonEvent) {
	result := ev.GetResult()
	repos, ok := ctx.Value(resultScopeKey{}).([]string)
	if result == nil || !ok {
		return
	}
	sealed, _ := ctx.Value(sealedCommandKey{}).(bool)
	scope := &commandResultScope{repos: repos, sealed: sealed}
	scope.stop = context.AfterFunc(ctx, func() { c.resultRepos.Delete(result) })
	c.resultRepos.Store(result, scope)
	// Cancellation may have run the cleanup before Store.
	if ctx.Err() != nil {
		c.resultRepos.Delete(result)
		scope.stop()
	}
}

func (c *StreamClient) takeResultScope(ev *pb.DaemonEvent) ([]string, bool) {
	value, _ := c.resultRepos.LoadAndDelete(ev.GetResult())
	scope, ok := value.(*commandResultScope)
	if !ok {
		return nil, false
	}
	scope.stop()
	return scope.repos, scope.sealed
}

func (c *StreamClient) sendCommandResult(ctx context.Context, outbound chan<- *pb.DaemonEvent, ev *pb.DaemonEvent) {
	select {
	case <-ctx.Done():
		c.takeResultScope(ev)
	case outbound <- ev:
	}
}
