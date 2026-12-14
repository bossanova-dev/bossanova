package deviceroster

import (
	"context"
	"crypto/ed25519"
	"errors"

	"github.com/recurser/bossd/internal/streamseal"
)

func (s *Service) SignViewerStatement(ctx context.Context, build func(deviceID string) ([]byte, error)) ([]byte, []byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if build == nil {
		return nil, nil, errors.New("viewer statement builder is required")
	}
	s.mu.RLock()
	roster, scope := s.roster, s.rosterScope
	s.mu.RUnlock()
	if roster == nil || s.currentScope() != scope {
		return nil, nil, ErrNotMember
	}
	if _, ok := roster.Active(s.id); !ok {
		return nil, nil, ErrNotMember
	}
	statement, err := build(s.id)
	if err != nil {
		return nil, nil, err
	}
	if len(statement) == 0 {
		return nil, nil, errors.New("viewer command statement is empty")
	}
	sig := ed25519.Sign(s.cfg.IdentityKey, streamseal.ViewerCommandSigningInput(statement))
	return statement, sig, nil
}
