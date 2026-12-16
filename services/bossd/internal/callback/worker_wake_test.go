package callback

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"
)

// A wake delivers a freshly triggered callback without waiting for the ticker.
func TestWorker_WakeDeliversWithoutWaitingForTicker(t *testing.T) {
	store := newStore(t)
	synctest.Test(t, func(t *testing.T) {
		deliverer := newCaptureDeliverer(nil)
		wake := domain.NewWaker()
		w := NewDeliveryWorker(WorkerConfig{
			Store:        store,
			Deliverer:    deliverer,
			Now:          time.Now,
			Owner:        "worker-1",
			Logger:       zerolog.Nop(),
			PollInterval: time.Hour,
			Wake:         wake,
		})
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); w.Run(ctx) }()
		synctest.Wait() // initial scan finished; worker parked on select

		cb := mustCreate(t, store, db.CreateGitHubCallbackParams{
			TargetChatID: "chat-1", RepoOwner: "acme", RepoName: "widgets", PRNumber: 7,
			Trigger: models.GitHubCallbackTriggerMerged, Message: "ship it now",
		})
		triggerActive(t, store, cb.ID, time.Now())
		wake.Wake()
		synctest.Wait()

		if deliverer.count() != 1 {
			t.Fatalf("deliverer called %d times after wake, want 1", deliverer.count())
		}
		cancel()
		<-done
	})
}
