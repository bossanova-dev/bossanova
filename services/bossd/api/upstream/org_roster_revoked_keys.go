package upstream

import (
	"context"
	"errors"

	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
)

func (s *OrganizationRosterSync) loadRevocations(ctx context.Context, scope deviceroster.Scope, store OrganizationRosterStore) error {
	s.mu.Lock()
	loaded := s.scope == scope && s.loadedRevocations
	s.mu.Unlock()
	if loaded {
		return nil
	}
	snapshots, err := store.List(ctx)
	if err != nil {
		return err
	}
	members := make(map[string][]*device.Roster)
	for _, snapshot := range snapshots {
		for user, member := range snapshot.Members {
			roster, err := verifyMemberRoster(user, member, domain.DeviceRosterSnapshot{}, nil)
			if err != nil {
				return err
			}
			members[user] = append(members[user], roster)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scope != scope || s.Owner() != scope {
		return errors.New("organization roster account changed during sync")
	}
	for user, rosters := range members {
		for _, roster := range rosters {
			s.rememberInactiveDevices(user, roster)
		}
	}
	s.loadedRevocations = true
	return nil
}

func (s *OrganizationRosterSync) rememberRevocations(scope deviceroster.Scope, members map[string]*device.Roster) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scope != scope || s.Owner() != scope {
		return errors.New("organization roster account changed during sync")
	}
	for user, roster := range members {
		s.rememberInactiveDevices(user, roster)
	}
	return nil
}

func (s *OrganizationRosterSync) rememberInactiveDevices(user string, roster *device.Roster) {
	for _, d := range roster.Devices() {
		if !d.Active {
			if s.revocations[user] == nil {
				s.revocations[user] = make(map[string]bool)
			}
			s.revocations[user][string(d.SigningPub)] = true
		}
	}
}
