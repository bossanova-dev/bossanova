package deviceroster

import (
	"bytes"
	"context"
	"fmt"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
)

func (s *Service) registerJoinBrowser(ctx context.Context, payload core.JoinPayload, scope Scope) (string, error) {
	if err := s.Sync(ctx); err != nil {
		return "", err
	}
	if s.currentScope() != scope {
		return "", core.ErrWrongUserScope
	}
	if s.Status().State != Member {
		return "", ErrNotMember
	}
	if s.cfg.RegisterBrowser == nil {
		return "", fmt.Errorf("%w: browser registration unavailable", ErrJoin)
	}
	registration, err := s.cfg.RegisterBrowser(ctx, payload)
	if err != nil {
		return "", err
	}
	if registration.ID == "" || !bytes.Equal(registration.SigningPub, payload.SigningPub) || !bytes.Equal(registration.SealingPub, payload.SealingPub) {
		return "", fmt.Errorf("%w: browser registration keys differ from join request", ErrJoin)
	}
	return registration.ID, nil
}

// RevokeBrowser signs revocation for known browser grants before local cleanup.
// Local-only pins need no cloud connection or registered owner.
func (s *Service) RevokeBrowser(ctx context.Context, cloudID string) error {
	s.syncMu.Lock()
	scope := s.currentScope()
	var err error
	if scope.UserID != "" && scope.AccountScope != "" {
		err = s.load(ctx)
		scope = s.scope
	}
	s.mu.RLock()
	device, known := s.device(cloudID)
	s.mu.RUnlock()
	s.syncMu.Unlock()
	if err != nil {
		return err
	}
	if !known || !device.Active || device.Kind != core.DeviceKindBrowser {
		return nil
	}
	return s.sign(ctx, core.Entry{Kind: core.KindRevoke, DeviceID: device.ID}, scope)
}
