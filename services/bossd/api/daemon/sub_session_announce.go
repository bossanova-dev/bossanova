package server

import (
	"context"
	"time"

	"github.com/recurser/bossd/internal/subsession"
)

// nestingSettle is the shortest gap between two placement passes, so a burst of
// session updates costs one.
const nestingSettle = time.Second

// supervisorRecheck is how often a pass runs without a poke: an orchestrator that
// goes quiet changes no session.
const supervisorRecheck = 5 * time.Minute

// PokeNesting reports that a session or an organization answer changed, so
// parents may have moved. It never blocks.
func (s *Server) PokeNesting() {
	select {
	case s.nestingPokes <- struct{}{}:
	default:
	}
}

// nesting is what a session was last announced with.
type nesting struct {
	at             subsession.Placement
	archivedMerged int
	// isSupervised is whether an orchestrator looks after its faults.
	isSupervised bool
}

// RunNesting announces every session whose parent, archived merged count or
// supervision changed, until ctx ends. Each can change without the session's row changing
// (the parent was archived, deleted or nested itself, a session appeared on its
// ticket, a sibling was archived, an organization answer arrived, or the
// orchestrator went quiet), and clients hold the last they were sent.
func (s *Server) RunNesting(ctx context.Context) {
	if s.nesting == nil || s.onSessionUpdated == nil {
		return
	}
	announced := map[string]nesting{}
	s.PokeNesting()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.nestingPokes:
		case <-time.After(supervisorRecheck):
		}
		announced = s.announceMoved(ctx, announced)
		select {
		case <-ctx.Done():
			return
		case <-time.After(nestingSettle):
		}
	}
}

// announceMoved announces the unarchived sessions nested differently from
// announced, and returns the current nesting.
func (s *Server) announceMoved(ctx context.Context, announced map[string]nesting) map[string]nesting {
	rows, err := s.sessions.ListActive(ctx, "")
	if err != nil {
		s.logger.Debug().Err(err).Msg("nesting: list sessions")
		return announced
	}
	pass := s.nesting.NewPass(rows...)
	current := make(map[string]nesting, len(rows))
	for _, row := range rows {
		at := pass.Place(ctx, row)
		now := nesting{at: at, archivedMerged: pass.ArchivedMerged(ctx, row, at), isSupervised: s.supervisor(ctx, row) != nil}
		current[row.ID] = now
		if now != announced[row.ID] {
			s.onSessionUpdated(ctx, s.sessionProtoWithRepo(ctx, row))
		}
	}
	return current
}
