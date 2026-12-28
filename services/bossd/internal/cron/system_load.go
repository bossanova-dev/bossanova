package cron

import (
	"context"
	"maps"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossd/internal/adapter/hostload"
	"github.com/recurser/bossd/internal/domain"
)

const (
	// loadRecheckInterval is how often a waiting fire looks at the computer
	// again.
	loadRecheckInterval = time.Minute
	// loadSettleTime is how long a new run is counted as extra load: the load
	// average takes about that long to show it. Without it, every job due at the
	// same minute would see the same calm computer and start together.
	loadSettleTime = time.Minute
)

// loadGate lets one fire at a time judge whether the computer has room.
type loadGate struct {
	read func() (hostload.Reading, error)

	mu      sync.Mutex
	started []*time.Time
	// waiting holds the jobs whose due fire is held back.
	waiting map[string]struct{}
}

func (g *loadGate) setWaiting(jobID string, isWaiting bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if isWaiting {
		g.waiting[jobID] = struct{}{}
	} else {
		delete(g.waiting, jobID)
	}
}

// WaitingJobIDs returns a copy of the jobs whose due fire waits for the
// computer to have room.
func (s *Scheduler) WaitingJobIDs() map[string]struct{} {
	if s.loadGate == nil {
		return nil
	}
	s.loadGate.mu.Lock()
	defer s.loadGate.mu.Unlock()
	return maps.Clone(s.loadGate.waiting)
}

// admit counts one more run and returns how to take it back, or says why the
// computer is too busy. An unreadable computer admits: a missing number must
// not stop every schedule.
func (g *loadGate) admit(now time.Time, logger zerolog.Logger) (release func(), busy string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	recent := g.started[:0]
	for _, at := range g.started {
		if now.Sub(*at) < loadSettleTime {
			recent = append(recent, at)
		}
	}
	g.started = recent
	reading, err := g.read()
	if err != nil {
		logger.Warn().Err(err).Msg("fire: system load unreadable; not waiting")
		return func() {}, ""
	}
	if busy := reading.Busy(len(recent)); busy != "" {
		return nil, busy
	}
	mine := &now
	g.started = append(g.started, mine)
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		for i, at := range g.started {
			if at == mine {
				g.started = append(g.started[:i], g.started[i+1:]...)
				return
			}
		}
	}, ""
}

// awaitSystemLoad holds a scheduled fire of a job that respects system load
// until the computer has room. It waits rather than dropping the fire, so a
// nightly job is not lost to a busy minute. It gives up, returning false, when
// the job's next fire is due (that fire takes over), when the job is edited or
// removed, or when the scheduler stops. release takes back the room of a fire
// that then started nothing.
func (s *Scheduler) awaitSystemLoad(ctx context.Context, jobID string) (release func(), ok bool) {
	noop := func() {}
	if s.loadGate == nil {
		return noop, true
	}
	logger := s.logger.With().Str("cron_job_id", jobID).Logger()
	entry, registered := s.entry(jobID)
	var nextFire time.Time
	if registered {
		nextFire = entry.sched.Next(s.nowFunc())
	}
	for isWaiting := false; ; isWaiting = true {
		job, err := s.store.Get(ctx, jobID)
		if err != nil || !job.IsEnabled || !job.ShouldRespectSystemLoad {
			// fire makes its own checks and records what it finds.
			return noop, true
		}
		release, busy := s.loadGate.admit(s.nowFunc(), logger)
		if busy == "" {
			return release, true
		}
		if !isWaiting {
			s.loadGate.setWaiting(jobID, true)
			defer s.loadGate.setWaiting(jobID, false)
			s.recordBlockedFire(ctx, job, domain.CronJobOutcomeSystemBusy, logger)
			logger.Info().Str("system_load", busy).Msg("fire: computer is busy; waiting for room")
		}
		if !registered || !s.nowFunc().Add(loadRecheckInterval).Before(nextFire) {
			logger.Info().Str("system_load", busy).Msg("fire: computer still busy; leaving it to the next scheduled run")
			return nil, false
		}
		select {
		case <-time.After(loadRecheckInterval):
		case <-s.stopping:
			return nil, false
		}
		if now, ok := s.entry(jobID); !ok || now.entryID != entry.entryID {
			return nil, false
		}
	}
}

func (s *Scheduler) entry(jobID string) (scheduledEntry, bool) {
	s.entriesMu.Lock()
	defer s.entriesMu.Unlock()
	entry, ok := s.entries[jobID]
	return entry, ok
}
