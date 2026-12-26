package server

import (
	"context"
	"errors"
)

// ArchiveByRule archives a session an automatic rule chose. It never defers:
// when the archive is pending, running or held by other work, or a chat is
// busy, it does nothing. eligible is asked again once the archive is claimed,
// so nothing is judged earlier than the archive. It reports whether the session
// was archived.
func (s *Server) ArchiveByRule(ctx context.Context, sessionID string, eligible func(context.Context) bool, record func(context.Context)) (bool, error) {
	err := s.archiveDeferral().runIfIdle(ctx, sessionID, func() error {
		// An archive that has started must finish even at shutdown.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), archiveRPCBudget)
		defer cancel()
		if !eligible(ctx) {
			return errArchiveHeld
		}
		return s.archiveUnlessAtRiskRecording(ctx, sessionID, record)
	})
	switch {
	case errors.Is(err, errArchiveHeld):
		return false, nil
	case err != nil:
		return false, err
	}
	return true, nil
}
