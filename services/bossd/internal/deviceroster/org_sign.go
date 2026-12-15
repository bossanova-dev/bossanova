package deviceroster

import (
	"context"

	"github.com/recurser/bossalib/contract/cloud/orgroster"
)

func (s *Service) SignOrganizationEntry(ctx context.Context, raw []byte) (orgroster.Record, error) {
	entry, err := orgroster.Decode(raw)
	if err != nil {
		return orgroster.Record{}, err
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if err := s.syncLocked(ctx); err != nil {
		return orgroster.Record{}, err
	}
	s.mu.RLock()
	roster, scope := s.roster, s.rosterScope
	s.mu.RUnlock()
	if roster == nil || s.currentScope() != scope {
		return orgroster.Record{}, ErrNotMember
	}
	if _, ok := roster.Active(s.id); !ok {
		return orgroster.Record{}, ErrNotMember
	}
	entry.SignerUserID = scope.UserID
	entry.SignerDeviceID = s.id
	if entry.Kind == orgroster.KindFound || entry.Kind == orgroster.KindRefound {
		root := roster.GenesisHash()
		entry.Subject = orgroster.Subject{UserID: scope.UserID, Role: orgroster.RoleAdmin, RosterRoot: root[:]}
	}
	return orgroster.Sign(entry, s.cfg.IdentityKey)
}
