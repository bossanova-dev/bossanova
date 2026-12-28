package cron

import (
	"context"
	"fmt"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

// SkipReasonMaxConcurrent: as many of the job's runs as it allows are already
// working.
const SkipReasonMaxConcurrent = "max_concurrent_runs"

// workingRunStates are the only states an agent works on a cron run in. A run
// whose PR waits on checks or review has left them.
var workingRunStates = []int{int(machine.CreatingWorktree), int(machine.StartingAgent), int(machine.ImplementingPlan)}

// reserveRun takes one of the job's MaxConcurrentRunCount places for a fire, or
// reports that all are taken. release gives the place back; call it once the
// fire's session exists or the fire ends, since a session counts for itself.
// Only allow_concurrent jobs have places: the other policies keep one run.
func (s *Scheduler) reserveRun(ctx context.Context, job *domain.CronJob) (release func(), isFull bool, err error) {
	if job.MaxConcurrentRunCount <= 0 || job.ConcurrencyPolicy != models.CronJobConcurrencyPolicyAllowConcurrent {
		return func() {}, false, nil
	}
	s.startingMu.Lock()
	defer s.startingMu.Unlock()
	working, err := s.workingRunCount(ctx, job.ID)
	if err != nil {
		return nil, false, err
	}
	if working+s.starting[job.ID] >= job.MaxConcurrentRunCount {
		return nil, true, nil
	}
	s.starting[job.ID]++
	return func() {
		s.startingMu.Lock()
		defer s.startingMu.Unlock()
		s.starting[job.ID]--
	}, false, nil
}

// workingRunCount counts the job's runs whose agent is still working, by the
// same test as the overlap check.
func (s *Scheduler) workingRunCount(ctx context.Context, jobID string) (int, error) {
	sessions, err := s.sessions.ListByStates(ctx, workingRunStates)
	if err != nil {
		return 0, fmt.Errorf("list working cron runs: %w", err)
	}
	count := 0
	for _, sess := range sessions {
		if sess.CronJobID == nil || *sess.CronJobID != jobID || sess.ArchivedAt != nil {
			continue
		}
		if s.activity == nil || s.activity.RunActive(sess) {
			count++
		}
	}
	return count, nil
}

// takeRunPlace is reserveRun with its refusals recorded: a non-empty reason
// blocks the fire. Unreadable sessions block it too, so the limit holds.
func (s *Scheduler) takeRunPlace(ctx context.Context, job *domain.CronJob, logger zerolog.Logger) (release func(), skipReason string) {
	release, isFull, err := s.reserveRun(ctx, job)
	if err != nil {
		logger.Warn().Err(err).Msg("fire: could not count the job's working runs; skipping")
		return nil, SkipReasonDBFetchError
	}
	if isFull {
		s.recordBlockedFire(ctx, job, domain.CronJobOutcomeMaxConcurrent, logger)
		logger.Info().Int("max_concurrent_runs", job.MaxConcurrentRunCount).Msg("fire: job is at its limit of working runs; skipping")
		return nil, SkipReasonMaxConcurrent
	}
	return release, ""
}
