package server

import (
	"cmp"
	"context"
	"slices"

	"github.com/recurser/bossd/internal/domain"
)

// loadSameCode reads the store once; from then on the mirror is what is served.
func (s *Server) loadSameCode(ctx context.Context) error {
	s.sameCodeMu.Lock()
	defer s.sameCodeMu.Unlock()
	if s.sameCodePairs != nil {
		return nil
	}
	pairs, err := s.sameCodeStore.List(ctx)
	if err != nil {
		return err
	}
	s.sameCodePairs = make(map[sameCodeKey]domain.SameCodePair, len(pairs))
	for _, p := range pairs {
		s.sameCodePairs[sameCodeKey{p.SessionID, p.OtherSessionID}] = p
	}
	return nil
}

// saveSameCode records what was decided about a pair, and shows it.
func (s *Server) saveSameCode(ctx context.Context, p domain.SameCodePair) {
	if err := s.sameCodeStore.Upsert(ctx, p); err != nil {
		s.logger.Warn().Err(err).Str("session_id", p.SessionID).Msg("same code: save a pair failed")
	}
	s.sameCodeMu.Lock()
	if s.sameCodePairs == nil {
		s.sameCodePairs = make(map[sameCodeKey]domain.SameCodePair)
	}
	s.sameCodePairs[sameCodeKey{p.SessionID, p.OtherSessionID}] = p
	delete(s.sameCodeFound, p.SessionID)
	s.sameCodeMu.Unlock()
	s.notifySessionUpdated(ctx, p.SessionID)
}

func (s *Server) forgetSameCode(ctx context.Context, p domain.SameCodePair) {
	if err := s.sameCodeStore.Delete(ctx, p.SessionID, p.OtherSessionID); err != nil {
		s.logger.Warn().Err(err).Str("session_id", p.SessionID).Msg("same code: forget a pair failed")
	}
	s.sameCodeMu.Lock()
	delete(s.sameCodePairs, sameCodeKey{p.SessionID, p.OtherSessionID})
	delete(s.sameCodeFound, p.SessionID)
	s.sameCodeMu.Unlock()
	s.notifySessionUpdated(ctx, p.SessionID)
}

// sameCodeDecided returns the pairs whose move is still to come, oldest first.
func (s *Server) sameCodeDecided() []domain.SameCodePair { return s.sameCodeWhere(isSameCodeMoving) }

func isSameCodeMoving(p domain.SameCodePair) bool {
	return p.State == domain.SameCodeStacking || p.State == domain.SameCodeConflicting
}

// sameCodeOf returns the pairs in which sessionID is the newer session.
func (s *Server) sameCodeOf(sessionID string) []domain.SameCodePair {
	return s.sameCodeWhere(func(p domain.SameCodePair) bool { return p.SessionID == sessionID })
}

func (s *Server) sameCodeWhere(is func(domain.SameCodePair) bool) []domain.SameCodePair {
	s.sameCodeMu.Lock()
	defer s.sameCodeMu.Unlock()
	var out []domain.SameCodePair
	for _, p := range s.sameCodePairs {
		if is(p) {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b domain.SameCodePair) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.SessionID, b.SessionID), cmp.Compare(a.OtherSessionID, b.OtherSessionID))
	})
	return out
}

func (s *Server) isSameCodeKnown(newer, older string) bool {
	s.sameCodeMu.Lock()
	defer s.sameCodeMu.Unlock()
	_, ok := s.sameCodePairs[sameCodeKey{newer, older}]
	return ok
}

// setSameCodeFound records, or with isFound unset clears, what a person is to
// decide about newer.
func (s *Server) setSameCodeFound(ctx context.Context, newer string, p domain.SameCodePair, isFound bool) {
	s.sameCodeMu.Lock()
	had, was := s.sameCodeFound[newer]
	if isFound {
		if s.sameCodeFound == nil {
			s.sameCodeFound = make(map[string]domain.SameCodePair)
		}
		s.sameCodeFound[newer] = p
	} else {
		delete(s.sameCodeFound, newer)
	}
	s.sameCodeMu.Unlock()
	if was != isFound || had != p {
		s.notifySessionUpdated(ctx, newer)
	}
}

func (s *Server) sameCodeTriedAt(sessionID string) string {
	s.sameCodeMu.Lock()
	defer s.sameCodeMu.Unlock()
	return s.sameCodeTried[sessionID]
}

func (s *Server) setSameCodeTried(sessionID, head string) {
	s.sameCodeMu.Lock()
	defer s.sameCodeMu.Unlock()
	if s.sameCodeTried == nil {
		s.sameCodeTried = make(map[string]string)
	}
	s.sameCodeTried[sessionID] = head
}
