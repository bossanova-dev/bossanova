package deviceroster

import (
	"context"
	"crypto/ed25519"
	"errors"
	"sync"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"
)

func (s *Service) device(id string) (core.Device, bool) {
	if s.roster == nil {
		return core.Device{}, false
	}
	if device, ok := s.roster.Active(id); ok {
		return device, true
	}
	if device, ok := s.roster.ByCloudID(id); ok {
		return device, true
	}
	for _, device := range s.roster.Devices() {
		if device.ID == id || (id != "" && device.CloudID == id) {
			return device, true
		}
	}
	return core.Device{}, false
}

func (s *Service) Get(_ context.Context, id string) (*domain.ViewerDeviceApproval, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.roster != nil && s.cfg.ResolveScope != nil && s.cfg.ResolveScope() != s.rosterScope {
		return nil, core.ErrWrongUserScope
	}
	device, known := s.device(id)
	if !known || device.Kind == core.DeviceKindHostedService {
		return nil, domain.ErrNotFound
	}
	if !device.Active {
		return nil, ErrRevoked
	}
	if len(device.SealingPub) != core.SealingKeySize {
		return nil, domain.ErrNotFound
	}
	return &domain.ViewerDeviceApproval{ViewerDeviceID: id, PublicKey: device.SealingPub, SigningPublicKey: device.SigningPub, Label: device.Label}, nil
}

func (s *Service) SigningKey(ctx context.Context, id string) (ed25519.PublicKey, error) {
	device, err := s.SigningDevice(ctx, id)
	if err != nil {
		return nil, err
	}
	return device.SigningPub, nil
}

// SigningDevice returns the active roster device id that may sign daemon
// commands, so a caller can tell a hosted service from the owner's own device.
func (s *Service) SigningDevice(_ context.Context, id string) (core.Device, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.roster != nil && s.cfg.ResolveScope != nil && s.cfg.ResolveScope() != s.rosterScope {
		return core.Device{}, core.ErrWrongUserScope
	}
	device, known := s.device(id)
	if !known || !device.CanSignCommands() {
		return core.Device{}, domain.ErrNotFound
	}
	return device, nil
}

func (s *Service) Subscribe(id string) (<-chan struct{}, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := make(chan struct{})
	if device, known := s.device(id); known && !device.Active {
		close(ch)
		return ch, func() {}
	}
	if s.subscribers[id] == nil {
		s.subscribers[id] = make(map[chan struct{}]struct{})
	}
	s.subscribers[id][ch] = struct{}{}
	return ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.subscribers[id], ch)
		if len(s.subscribers[id]) == 0 {
			delete(s.subscribers, id)
		}
	}
}

type ApprovalReader interface {
	Get(context.Context, string) (*domain.ViewerDeviceApproval, error)
	Subscribe(string) (<-chan struct{}, func())
}

type CombinedApprovals struct {
	roster ApprovalReader
	local  ApprovalReader
}

func CombineApprovals(roster, local ApprovalReader) *CombinedApprovals {
	return &CombinedApprovals{roster: roster, local: local}
}

func (c *CombinedApprovals) Get(ctx context.Context, id string) (*domain.ViewerDeviceApproval, error) {
	approval, err := c.roster.Get(ctx, id)
	if !errors.Is(err, domain.ErrNotFound) {
		return approval, err
	}
	return c.local.Get(ctx, id)
}

func (c *CombinedApprovals) Subscribe(id string) (<-chan struct{}, func()) {
	a, unsubscribeA := c.roster.Subscribe(id)
	b, unsubscribeB := c.local.Subscribe(id)
	revoked := make(chan struct{})
	stop := make(chan struct{})
	var once sync.Once
	done := safego.Go(zerolog.Nop(), func() {
		select {
		case <-a:
			close(revoked)
		case <-b:
			close(revoked)
		case <-stop:
		}
	})
	return revoked, func() { once.Do(func() { close(stop); <-done; unsubscribeA(); unsubscribeB() }) }
}

// VerifiedRoster returns the owner chain only while the registered account still matches it.
func (s *Service) VerifiedRoster(_ context.Context) (*core.Roster, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.roster == nil || s.cfg.ResolveScope != nil && s.cfg.ResolveScope() != s.rosterScope {
		return nil, domain.ErrNotFound
	}
	return s.roster, nil
}

// HasOtherActiveDevice reports whether the locally verified device roster has
// at least one active device other than this daemon itself.
func (s *Service) HasOtherActiveDevice() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.roster == nil || (s.cfg.ResolveScope != nil && s.cfg.ResolveScope() != s.rosterScope) {
		return false
	}
	for _, d := range s.roster.Devices() {
		if d.Active && d.ID != s.id {
			return true
		}
	}
	return false
}
