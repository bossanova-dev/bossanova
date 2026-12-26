package upstream

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/recurser/bossd/internal/adapter/tmux"
	"github.com/rs/zerolog"
)

// countingTerminalOpener refuses every stream and reports each dial.
type countingTerminalOpener struct{ dialled chan struct{} }

func (o countingTerminalOpener) TerminalStream(context.Context) terminalBidiStream {
	stream := newFakeTerminalStream()
	_ = stream.CloseRequest()
	o.dialled <- struct{}{}
	return stream
}

func TestTerminalStreamMachineLimitRedialsAtTheStreamPace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var refused atomic.Bool
		refused.Store(true)
		clock := newFakeClock()
		opener := countingTerminalOpener{dialled: make(chan struct{}, 8)}
		client := NewTerminalStreamClient(TerminalStreamClientConfig{
			TargetObjects:      dispatcherTargetFixture{},
			CloudControl:       fixedCloudControl("full"),
			Opener:             opener,
			Chats:              &fakeChatLookup{},
			TmuxClient:         tmux.NewClient(tmux.WithCommandFactory((&recordingCmdFactory{}).factory)),
			Logger:             zerolog.Nop(),
			Clock:              clock,
			IsOverMachineLimit: refused.Load,
		})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- client.Run(ctx) }()
		defer func() {
			cancel()
			<-done
		}()

		advance := func(d time.Duration) int {
			clock.Advance(d)
			synctest.Wait()
			dials := len(opener.dialled)
			for range dials {
				<-opener.dialled
			}
			return dials
		}

		if got := advance(0); got != 1 {
			t.Fatalf("dials at start = %d, want 1", got)
		}
		// The DaemonStream wakes this stream when it sends its snapshot, which is
		// before bosso has answered. That must not cost an extra dial.
		client.CycleStream()
		if got := advance(machineLimitRetryInterval - time.Second); got != 0 {
			t.Fatalf("dials before the slow interval = %d, want 0", got)
		}
		if got := advance(time.Second); got != 1 {
			t.Fatalf("dials at the slow interval = %d, want 1", got)
		}

		// Admission lands after that wake, so the wait has to notice it itself.
		refused.Store(false)
		if got := advance(machineLimitSettle); got != 1 {
			t.Fatalf("dials once admitted = %d, want 1", got)
		}
	})
}
