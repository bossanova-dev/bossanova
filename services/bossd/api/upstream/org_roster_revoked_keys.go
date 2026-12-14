package upstream

import (
	"context"
	"errors"

	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	org "github.com/recurser/bossalib/contract/cloud/orgroster"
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
	persisted := make(map[string]*org.Roster, len(snapshots))
	for _, snapshot := range snapshots {
		snapshotMembers := make(map[string]*device.Roster, len(snapshot.Members))
		for user, member := range snapshot.Members {
			roster, err := verifyMemberRoster(user, member, domain.DeviceRosterSnapshot{}, nil)
			if err != nil {
				return err
			}
			members[user] = append(members[user], roster)
			snapshotMembers[user] = roster
		}
		orgID, roster, err := verifyPersistedOrganization(snapshot, snapshotMembers)
		if err != nil {
			return err
		}
		if orgID != "" && roster != nil {
			if cur := persisted[orgID]; cur == nil || roster.Head().Seq >= cur.Head().Seq {
				persisted[orgID] = roster
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scope != scope || s.Owner() != scope {
		return errors.New("organization roster account changed during sync")
	}
	before := s.snapshotSubscribersLocked(scope.UserID)
	for user, rosters := range members {
		for _, roster := range rosters {
			s.rememberInactiveDevices(user, roster)
		}
	}
	for orgID, roster := range persisted {
		s.rememberPersistedRosterLocked(orgID, roster)
	}
	s.loadedRevocations = true
	s.revokeChangedSubscribersLocked(scope.UserID, before)
	return nil
}

func verifyPersistedOrganization(snapshot domain.OrganizationRosterSnapshot, members map[string]*device.Roster) (string, *org.Roster, error) {
	if len(snapshot.Records) == 0 || snapshot.Head == nil {
		return "", nil, nil
	}
	first, err := org.Decode(snapshot.Records[0].Entry)
	if err != nil {
		return "", nil, err
	}
	records := make([]org.Record, 0, len(snapshot.Records))
	for _, r := range snapshot.Records {
		records = append(records, org.Record{Entry: r.Entry, Signature: r.Signature})
	}
	// The stored head was verified before it was persisted, as syncOrganization
	// trusts it; pinning it keeps a later signer revocation from failing the load.
	pinned := &org.Head{Seq: snapshot.Head.Seq, Hash: snapshot.Head.EntryHash}
	roster, err := org.Verify(first.OrganizationID, records, pinned, org.UserRostersFunc(func(user string, root [32]byte) (*device.Roster, error) {
		r := members[user]
		if r == nil || r.GenesisHash() != root {
			return nil, org.ErrRosterUnavailable
		}
		return r, nil
	}))
	if err != nil {
		return "", nil, err
	}
	if roster.Head() != (org.Head{Seq: snapshot.Head.Seq, Hash: snapshot.Head.EntryHash}) {
		return "", nil, errors.New("organization roster head mismatch")
	}
	return first.OrganizationID, roster, nil
}

func (s *OrganizationRosterSync) rememberRevocations(scope deviceroster.Scope, members map[string]*device.Roster) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scope != scope || s.Owner() != scope {
		return errors.New("organization roster account changed during sync")
	}
	before := s.snapshotSubscribersLocked(scope.UserID)
	for user, roster := range members {
		s.rememberInactiveDevices(user, roster)
	}
	s.revokeChangedSubscribersLocked(scope.UserID, before)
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
