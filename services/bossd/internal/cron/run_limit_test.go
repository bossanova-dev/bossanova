package cron

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

// activeSessions reports only the named sessions as working.
type activeSessions map[string]bool

func (a activeSessions) RunActive(sess *models.Session) bool { return a[sess.ID] }

func TestRunLimitCountsOnlyWorkingRuns_ScheduledJobs_AC554601(t *testing.T) {
	job := makeJob("build", "@every 1m", true)
	job.ConcurrencyPolicy = models.CronJobConcurrencyPolicyAllowConcurrent
	job.MaxConcurrentRunCount = 2
	store := newFakeStore()
	store.put(job)
	other := "plan"
	sessions := newFakeSessionStore()
	for _, sess := range []*models.Session{
		{ID: "working", CronJobID: &job.ID, State: machine.ImplementingPlan},
		{ID: "stopped", CronJobID: &job.ID, State: machine.ImplementingPlan},
		{ID: "in-review", CronJobID: &job.ID, State: machine.ReadyForReview},
		{ID: "other-job", CronJobID: &other, State: machine.ImplementingPlan},
	} {
		sessions.put(sess)
	}
	activity := activeSessions{"working": true, "in-review": true, "other-job": true}
	creator := newFakeCreator()
	s := newTestScheduler(t, store, sessions, creator)
	s.activity = activity

	if _, reason, err := s.RunNow(context.Background(), job.ID); err != nil || reason != "" {
		t.Fatalf("with one working run: reason %q, err %v; want a started run", reason, err)
	}

	sessions.put(&models.Session{ID: "second", CronJobID: &job.ID, State: machine.ImplementingPlan})
	activity["second"] = true
	_, reason, err := s.RunNow(context.Background(), job.ID)
	if err != nil || reason != SkipReasonMaxConcurrent {
		t.Fatalf("with two working runs: reason %q, err %v; want %q", reason, err, SkipReasonMaxConcurrent)
	}
	if last := store.lastRunCalls[len(store.lastRunCalls)-1]; last.outcome != domain.CronJobOutcomeMaxConcurrent {
		t.Errorf("recorded outcome = %q, want %q", last.outcome, domain.CronJobOutcomeMaxConcurrent)
	}
	if got := len(creator.calls); got != 1 {
		t.Errorf("sessions created = %d, want 1", got)
	}
}

// Two fires of one job at the same moment must not both take the last place.
func TestRunLimitHoldsWhileARunIsStarting(t *testing.T) {
	job := makeJob("build", "@every 1m", true)
	job.ConcurrencyPolicy = models.CronJobConcurrencyPolicyAllowConcurrent
	job.MaxConcurrentRunCount = 1
	s := newTestScheduler(t, newFakeStore(), newFakeSessionStore(), newFakeCreator())

	release, isFull, err := s.reserveRun(context.Background(), job)
	if err != nil || isFull {
		t.Fatalf("first place: full %v, err %v", isFull, err)
	}
	if _, isFull, _ := s.reserveRun(context.Background(), job); !isFull {
		t.Fatal("a second fire took a place while the first was starting")
	}
	release()
	if _, isFull, _ := s.reserveRun(context.Background(), job); isFull {
		t.Fatal("the place was not given back")
	}
}

func (f *fakeSessionStore) ListByStates(_ context.Context, states []int) ([]*models.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.DeleteFunc(slices.Collect(maps.Values(f.sessions)), func(sess *models.Session) bool {
		return !slices.Contains(states, int(sess.State))
	}), nil
}
