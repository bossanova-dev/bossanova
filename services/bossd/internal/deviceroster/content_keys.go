package deviceroster

import (
	"context"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
)

// SyncVerifiedRoster returns the current immutable projection only after synchronization.
func (s *Service) SyncVerifiedRoster(ctx context.Context) (*core.Roster, Scope, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if err := s.syncLocked(ctx); err != nil {
		return nil, Scope{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.roster == nil || s.status.State != Member || s.currentScope() != s.rosterScope {
		return nil, Scope{}, ErrNotMember
	}
	return s.roster, s.rosterScope, nil
}

func (s *Service) sealingPublicKey() ([]byte, error) {
	if s.cfg.ResolveSealingPublicKey != nil {
		return s.cfg.ResolveSealingPublicKey()
	}
	return s.cfg.SealingPublicKey, nil
}
