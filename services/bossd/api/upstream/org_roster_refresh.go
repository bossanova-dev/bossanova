package upstream

import (
	"context"
	"errors"
	"time"

	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/rs/zerolog/log"
)

func (c *StreamClient) startOrganizationRefresh(ctx context.Context) <-chan struct{} {
	if c.organizationRoster == nil {
		done := make(chan struct{})
		close(done)
		return done
	}
	if err := c.organizationRoster.requestRefresh(); err != nil {
		c.logger.Warn().Err(err).Msg("organization roster refresh unavailable")
	}
	return safego.Go(c.logger, func() { c.organizationRoster.runRefreshes(ctx) })
}

func (s *OrganizationRosterSync) invalidateOrganizations() (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.currentScope(); err != nil {
		return 0, err
	}
	s.epoch++
	clear(s.generations)
	clear(s.verified)
	return s.epoch, nil
}

func (s *OrganizationRosterSync) invalidateOrganization(id string, epoch *uint64) (deviceroster.Scope, uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	scope, err := s.currentScope()
	if err != nil {
		return scope, 0, err
	}
	if epoch != nil && *epoch != s.epoch {
		return scope, 0, errors.New("organization roster refresh superseded")
	}
	s.revision++
	s.generations[id] = s.revision
	delete(s.verified, id)
	return scope, s.revision, nil
}

func (s *OrganizationRosterSync) refreshRequests() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.requests == nil {
		s.requests = make(chan struct{}, 1)
	}
	return s.requests
}

func (s *OrganizationRosterSync) organizationPending(id string, epoch uint64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.currentScope(); err != nil {
		return false, err
	}
	if epoch != s.epoch {
		return false, errors.New("organization roster refresh superseded")
	}
	_, verified := s.verified[id]
	return !verified, nil
}

func (s *OrganizationRosterSync) refreshPending(ctx context.Context) error {
	s.mu.Lock()
	_, err := s.currentScope()
	epoch := s.epoch
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return s.syncOrganizations(ctx, epoch)
}

func (s *OrganizationRosterSync) requestRefresh() error {
	if _, err := s.invalidateOrganizations(); err != nil {
		return err
	}
	s.refreshRequests()
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case s.requests <- struct{}{}:
	default:
	}
	return nil
}

func (s *OrganizationRosterSync) runRefreshes(ctx context.Context) {
	requests := s.refreshRequests()
	var retry <-chan time.Time
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	delay := time.Second
	for {
		select {
		case <-ctx.Done():
			return
		case <-requests:
		case <-retry:
		}
		if err := s.refreshPending(ctx); err != nil {
			log.Warn().Err(err).Msg("organization roster refresh incomplete; retrying")
			if timer == nil {
				timer = time.NewTimer(delay)
			} else {
				timer.Reset(delay)
			}
			retry = timer.C
			delay = min(2*delay, 30*time.Second)
		} else {
			if timer != nil {
				timer.Stop()
			}
			retry = nil
			delay = time.Second
		}
	}
}

func (s *OrganizationRosterSync) publishOrganization(scope deviceroster.Scope, id string, revision uint64, verified verifiedOrganization) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scope != scope || s.Owner() != scope {
		return errors.New("organization roster account changed during sync")
	}
	// A newer notification invalidates authority even while this refresh is in flight.
	if pending, present := s.generations[id]; present && pending == revision {
		s.verified[id] = verified
	}
	return nil
}
