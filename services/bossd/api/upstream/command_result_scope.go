package upstream

import (
	"context"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/contentkeys"
)

type resultScopeKey struct{}

// sealedCommandKey marks a command that arrived sealed: only a sealing client
// can open a sealed result, so only its results seal their content.
type sealedCommandKey struct{}
type sealedCommandScopeKey struct{}
type commandResultScope struct {
	repos       []string
	sealed      bool
	sealedScope contentkeys.Scope
	stop        func() bool
}

// Bind the actual result, never the caller-supplied correlation ID: IDs can be
// reused while an earlier asynchronous command is still in flight.
func (c *StreamClient) bindResultScope(ctx context.Context, ev *pb.DaemonEvent) {
	result := ev.GetResult()
	repos, ok := ctx.Value(resultScopeKey{}).([]string)
	sealed, _ := ctx.Value(sealedCommandKey{}).(bool)
	if result == nil || (!ok && !sealed) {
		return
	}
	sealedScope, _ := ctx.Value(sealedCommandScopeKey{}).(contentkeys.Scope)
	scope := &commandResultScope{repos: repos, sealed: sealed, sealedScope: sealedScope}
	scope.stop = context.AfterFunc(ctx, func() { c.resultRepos.Delete(result) })
	c.resultRepos.Store(result, scope)
	// Cancellation may have run the cleanup before Store.
	if ctx.Err() != nil {
		c.resultRepos.Delete(result)
		scope.stop()
	}
}

func (c *StreamClient) takeResultScope(ev *pb.DaemonEvent) ([]string, bool, contentkeys.Scope) {
	value, _ := c.resultRepos.LoadAndDelete(ev.GetResult())
	scope, ok := value.(*commandResultScope)
	if !ok {
		return nil, false, contentkeys.Scope{}
	}
	scope.stop()
	return scope.repos, scope.sealed, scope.sealedScope
}

func (c *StreamClient) sendCommandResult(ctx context.Context, outbound chan<- *pb.DaemonEvent, ev *pb.DaemonEvent) {
	select {
	case <-ctx.Done():
		c.takeResultScope(ev)
	case outbound <- ev:
	}
}
