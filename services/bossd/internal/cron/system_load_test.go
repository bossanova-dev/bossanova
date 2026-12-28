package cron

import (
	"context"
	"io"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossd/internal/adapter/hostload"
	"github.com/recurser/bossd/internal/domain"
)

func loadTestScheduler(t *testing.T, job *domain.CronJob, creator *fakeCreator, load *atomic.Int32) (*Scheduler, *fakeStore) {
	t.Helper()
	store := newFakeStore()
	store.put(job)
	s := New(Config{
		Store: store, Sessions: newFakeSessionStore(), Repos: newFakeRepoStore(), Creator: creator,
		Logger: zerolog.New(io.Discard),
		SystemLoad: func() (hostload.Reading, error) {
			return hostload.Reading{CoreCount: 10, Load: float64(load.Load()), TotalBytes: 32 << 30, AvailableBytes: 20 << 30}, nil
		},
	})
	if err := s.AddJob(job); err != nil {
		t.Fatalf("AddJob: %v", err)
	}
	return s, store
}

func TestScheduledFireWaitsForACalmComputer_ScheduledJobs_AC554602(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		job := makeJob("nightly", "@every 1h", true)
		job.ShouldRespectSystemLoad = true
		creator := newFakeCreator()
		var load atomic.Int32
		load.Store(30)
		s, store := loadTestScheduler(t, job, creator, &load)

		done := make(chan struct{})
		go func() { defer close(done); s.fireJob(job.ID) }()
		time.Sleep(5*time.Minute + time.Second)
		synctest.Wait()
		if creator.entered.Load() != 0 {
			t.Fatal("started a run on a busy computer")
		}
		if _, ok := s.WaitingJobIDs()[job.ID]; !ok {
			t.Fatal("the waiting job is not reported as waiting")
		}
		if got := len(store.lastRunCalls); got != 1 || store.lastRunCalls[0].outcome != domain.CronJobOutcomeSystemBusy {
			t.Fatalf("recorded %+v, want one %q", store.lastRunCalls, domain.CronJobOutcomeSystemBusy)
		}

		load.Store(1)
		<-done
		if len(creator.calls) != 1 {
			t.Fatalf("runs once calm = %d, want 1", len(creator.calls))
		}
		if len(s.WaitingJobIDs()) != 0 {
			t.Fatal("a started job is still reported as waiting")
		}
	})
}

func TestWaitingFireLeavesABusyComputerToTheNextFire(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		job := makeJob("build", "@every 10m", true)
		job.ShouldRespectSystemLoad = true
		creator := newFakeCreator()
		var load atomic.Int32
		load.Store(30)
		s, _ := loadTestScheduler(t, job, creator, &load)
		start := time.Now()
		s.fireJob(job.ID)
		if waited := time.Since(start); waited >= 10*time.Minute || len(creator.calls) != 0 {
			t.Fatalf("waited %s and started %d runs; want to give up before the next fire", waited, len(creator.calls))
		}
	})
}

func TestStopReleasesAWaitingFire(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		job := makeJob("nightly", "@every 24h", true)
		job.ShouldRespectSystemLoad = true
		var load atomic.Int32
		load.Store(30)
		s, _ := loadTestScheduler(t, job, newFakeCreator(), &load)
		start := time.Now()
		go s.fireJob(job.ID)
		synctest.Wait()
		if err := s.Stop(context.Background()); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		synctest.Wait()
		if waited := time.Since(start); waited != 0 {
			t.Fatalf("the fire held Stop for %s", waited)
		}
	})
}

// Jobs due at the same minute all see the same calm reading, so each start is
// counted until the load average can show it.
func TestLoadGateStaggersRunsDueTogether(t *testing.T) {
	gate := &loadGate{read: func() (hostload.Reading, error) {
		return hostload.Reading{CoreCount: 4, Load: 0.5, TotalBytes: 16 << 30, AvailableBytes: 12 << 30}, nil
	}}
	now := time.Unix(1700000000, 0)
	release, busy := gate.admit(now, zerolog.Nop())
	if busy != "" {
		t.Fatalf("first run refused: %s", busy)
	}
	if _, busy := gate.admit(now, zerolog.Nop()); busy == "" {
		t.Fatal("second run started in the same minute on a four-core computer")
	}
	release()
	if _, busy := gate.admit(now, zerolog.Nop()); busy != "" {
		t.Fatalf("a run that started nothing kept its room: %s", busy)
	}
	if _, busy := gate.admit(now.Add(loadSettleTime), zerolog.Nop()); busy != "" {
		t.Fatalf("a settled run is still counted: %s", busy)
	}
}
