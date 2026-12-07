package deviceroster

import (
	"context"
	"errors"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
)

func (s *Service) carryOverLocked(ctx context.Context) error {
	if s.cfg.CarryOver == nil || s.Status().State != Member {
		return nil
	}
	scope := s.scope
	subjects, err := s.cfg.CarryOver(ctx)
	if err != nil {
		return err
	}
	for _, subject := range subjects {
		if err := s.carryOverDeviceLocked(ctx, subject, scope); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) carryOverDeviceLocked(ctx context.Context, subject core.Device, scope Scope) error {
	for attempt := 0; attempt < 2; attempt++ {
		if s.scope != scope || s.currentScope() != scope {
			return core.ErrWrongUserScope
		}
		s.mu.RLock()
		roster := s.roster
		s.mu.RUnlock()
		if roster == nil {
			return ErrNotMember
		}
		if _, ok := roster.Active(s.id); !ok {
			return ErrNotMember
		}
		for _, known := range roster.Devices() {
			if known.ID == subject.ID || (subject.CloudID != "" && known.CloudID == subject.CloudID) {
				return nil
			}
		}
		err := s.appendLocked(ctx, addEntry(subject), roster.Head())
		if errors.Is(err, ErrHeadMismatch) && attempt == 0 {
			if err := s.syncLocked(ctx); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		return s.syncLocked(ctx)
	}
	return ErrHeadMismatch
}

// CredentialDevices returns verified daemon identities; nil means no roster has been verified.
func (s *Service) CredentialDevices() (map[string]core.Device, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.roster != nil && s.currentScope() != s.rosterScope {
		return nil, core.ErrWrongUserScope
	}
	if s.roster == nil {
		return nil, nil
	}
	devices := make(map[string]core.Device)
	for _, d := range s.roster.Devices() {
		if d.Kind == core.DeviceKindDaemon {
			devices[string(d.SigningPub)] = d
		}
	}
	return devices, nil
}
