package broadcast

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"
)

// A wake delivers a freshly resolved broadcast without waiting for the ticker.
func TestWorker_WakeDeliversWithoutWaitingForTicker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newFakeStore()
		deliverer := newCaptureDeliverer(nil)
		wake := domain.NewWaker()
		w := NewDeliveryWorker(WorkerConfig{
			Store:        store,
			Deliverer:    deliverer,
			Now:          time.Now,
			Owner:        testOwnerPrefix,
			Logger:       zerolog.Nop(),
			PollInterval: time.Hour,
			Wake:         wake,
		})
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); w.Run(ctx) }()
		synctest.Wait() // initial scan finished; worker parked on select

		store.addBroadcast("ship it now", time.Now().Add(time.Hour), "chat-1")
		wake.Wake()
		synctest.Wait()

		if deliverer.count() != 1 {
			t.Fatalf("deliverer called %d times after wake, want 1", deliverer.count())
		}
		cancel()
		<-done
	})
}
