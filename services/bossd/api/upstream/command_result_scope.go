package upstream

import (
	"context"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/contentkeys"
)

type resultScopeKey struct{}

type sealedCommandKey struct{}
type sealedCommandScopeKey struct{}
type keepErrorTextKey struct{}
type commandResultScope struct {
	repos         []string
	sealedScope   contentkeys.Scope
	keepErrorText bool
	stop          func() bool
}

func markTriggerErrors(ctx context.Context, cmd *pb.OrchestratorCommand) context.Context {
	switch cmd.GetCmd().(type) {
	case *pb.OrchestratorCommand_LaunchTriggerSession, *pb.OrchestratorCommand_RunTriggerGate:
		return context.WithValue(ctx, keepErrorTextKey{}, true)
	default:
		return ctx
	}
}

// Bind the actual result, never the caller-supplied correlation ID: IDs can be
// reused while an earlier asynchronous command is still in flight.
func (c *StreamClient) bindResultScope(ctx context.Context, ev *pb.DaemonEvent) {
	result := ev.GetResult()
	repos, ok := ctx.Value(resultScopeKey{}).([]string)
	sealedScope, hasSealedScope := ctx.Value(sealedCommandScopeKey{}).(contentkeys.Scope)
	keepErrorText, _ := ctx.Value(keepErrorTextKey{}).(bool)
	if result == nil || (!ok && !hasSealedScope && !keepErrorText) {
		return
	}
	scope := &commandResultScope{repos: repos, sealedScope: sealedScope, keepErrorText: keepErrorText}
	scope.stop = context.AfterFunc(ctx, func() { c.resultRepos.Delete(result) })
	c.resultRepos.Store(result, scope)
	// Cancellation may have run the cleanup before Store.
	if ctx.Err() != nil {
		c.resultRepos.Delete(result)
		scope.stop()
	}
}

func (c *StreamClient) takeResultScope(ev *pb.DaemonEvent) ([]string, contentkeys.Scope, bool) {
	value, _ := c.resultRepos.LoadAndDelete(ev.GetResult())
	scope, ok := value.(*commandResultScope)
	if !ok {
		return nil, contentkeys.Scope{}, false
	}
	scope.stop()
	return scope.repos, scope.sealedScope, scope.keepErrorText
}

func (c *StreamClient) sendCommandResult(ctx context.Context, outbound chan<- *pb.DaemonEvent, ev *pb.DaemonEvent) {
	select {
	case <-ctx.Done():
		c.takeResultScope(ev)
	case outbound <- ev:
	}
}
