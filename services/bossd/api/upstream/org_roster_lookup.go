package upstream

import (
	"bytes"
	"crypto/ed25519"

	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	org "github.com/recurser/bossalib/contract/cloud/orgroster"
)

func (s *OrganizationRosterSync) findTeammateDevice(owner, id string, alias bool) (match device.Device, role org.Role, matchedUsers map[string]struct{}, found, valid bool) {
	valid = true
	for _, v := range s.verified {
		if _, _, active := v.roster.Role(owner); !active {
			continue
		}
		for _, member := range v.roster.Members() {
			if member.UserID == owner {
				continue
			}
			if _, _, active := v.roster.Role(member.UserID); !active {
				continue
			}
			var memberMatched bool
			match, memberMatched, found, valid = scanMemberDevices(v.members[member.UserID], s.revocations[member.UserID], id, alias, match, found, valid)
			if memberMatched {
				if matchedUsers == nil {
					matchedUsers = make(map[string]struct{}, 1)
				}
				matchedUsers[member.UserID] = struct{}{}
			}
		}
	}
	if !found || !valid {
		return match, "", nil, found, valid
	}
	return match, s.narrowMatchedUsersRole(owner, matchedUsers), matchedUsers, found, valid
}

type teammateSubscriptionState struct {
	device device.Device
	role   org.Role
	users  map[string]struct{}
	// pendingNarrowed marks a role read while the organization list was
	// unrecorded or an organization was pending, which narrows every teammate
	// to member until the refresh settles.
	pendingNarrowed bool
}

func (s *OrganizationRosterSync) lookupTeammateLocked(owner, id string) (teammateSubscriptionState, bool) {
	for _, alias := range []bool{false, true} {
		d, role, users, found, valid := s.findTeammateDevice(owner, id, alias)
		if found {
			if !valid {
				return teammateSubscriptionState{}, false
			}
			return teammateSubscriptionState{device: d, role: role, users: users, pendingNarrowed: s.rolesNarrowedLocked()}, true
		}
	}
	return teammateSubscriptionState{}, false
}

func (s *OrganizationRosterSync) snapshotSubscribersLocked(owner string) map[string]teammateSubscriptionState {
	if len(s.subscribers) == 0 || owner == "" {
		return nil
	}
	before := make(map[string]teammateSubscriptionState, len(s.subscribers))
	for id := range s.subscribers {
		if state, ok := s.lookupTeammateLocked(owner, id); ok {
			before[id] = state
		}
	}
	return before
}

// revokeSubscribersLocked closes id's subscriptions and drops its hold, so a
// later attach is judged only by the authorization it opened under.
func (s *OrganizationRosterSync) revokeSubscribersLocked(id string) {
	for ch := range s.subscribers[id] {
		close(ch)
	}
	delete(s.subscribers, id)
	delete(s.held, id)
}

func (s *OrganizationRosterSync) revokeActiveSubscribersLocked() {
	for id := range s.snapshotSubscribersLocked(s.scope.UserID) {
		s.revokeSubscribersLocked(id)
	}
}

// revokeChangedSubscribersLocked revokes subscribers whose device vanished or
// changed, or whose role changed. A role change seen while roles are narrowed
// may be that narrowing alone, so a sync that owns settlement holds it instead.
func (s *OrganizationRosterSync) revokeChangedSubscribersLocked(owner string, before map[string]teammateSubscriptionState) {
	for id, prev := range before {
		after, ok := s.lookupTeammateLocked(owner, id)
		switch {
		case !ok || !sameTeammateDevice(prev, after):
			s.revokeSubscribersLocked(id)
		case prev.role == after.role:
		case (prev.pendingNarrowed || after.pendingNarrowed) && s.syncOwnedLocked():
			s.holdSubscriberLocked(id, prev)
		default:
			s.revokeSubscribersLocked(id)
		}
	}
}

func sameTeammateAuthorization(a, b teammateSubscriptionState) bool {
	return a.role == b.role && sameTeammateDevice(a, b)
}

func sameTeammateDevice(a, b teammateSubscriptionState) bool {
	return a.device.ID == b.device.ID &&
		bytes.Equal(a.device.SealingPub, b.device.SealingPub) &&
		bytes.Equal(a.device.SigningPub, b.device.SigningPub)
}

func subscriberAffectedByOrg(roster *org.Roster, owner string, users map[string]struct{}) bool {
	if _, _, active := roster.Role(owner); !active {
		return false
	}
	for userID := range users {
		if _, _, active := roster.Role(userID); active {
			return true
		}
	}
	return false
}

// rolesNarrowedLocked reports whether some organization's roster is unknown:
// the current epoch has not recorded its list, or a listed one is unverified.
func (s *OrganizationRosterSync) rolesNarrowedLocked() bool {
	return !s.listed || len(s.pendingOrgs) > 0
}

func (s *OrganizationRosterSync) narrowMatchedUsersRole(owner string, matchedUsers map[string]struct{}) org.Role {
	if s.rolesNarrowedLocked() {
		return org.RoleMember
	}
	var role org.Role
	for _, v := range s.verified {
		role = narrowRosterUsersRole(v.roster, owner, matchedUsers, role)
	}
	for id, roster := range s.persisted {
		if _, live := s.verified[id]; live {
			continue
		}
		role = narrowRosterUsersRole(roster, owner, matchedUsers, role)
	}
	return role
}

func narrowRosterUsersRole(roster *org.Roster, owner string, matchedUsers map[string]struct{}, role org.Role) org.Role {
	if roster == nil {
		return role
	}
	if _, _, active := roster.Role(owner); !active {
		return role
	}
	for userID := range matchedUsers {
		if memberRole, _, active := roster.Role(userID); active {
			role = narrowTeammateRole(role, memberRole)
		}
	}
	return role
}

func narrowTeammateRole(current, next org.Role) org.Role {
	if next != org.RoleAdmin {
		return org.RoleMember
	}
	if current == "" {
		return org.RoleAdmin
	}
	return current
}

func scanMemberDevices(
	r *device.Roster,
	revoked map[string]bool,
	id string,
	alias bool,
	match device.Device,
	found, valid bool,
) (device.Device, bool, bool, bool) {
	if r == nil {
		return match, false, found, valid
	}
	matched := false
	for _, d := range r.Devices() {
		if !teammateDeviceMatches(d, revoked, id, alias) {
			continue
		}
		if !teammateDeviceConsistent(d, revoked, match, found) {
			valid = false
		}
		match, matched, found = d, true, true
	}
	return match, matched, found, valid
}

func teammateDeviceMatches(d device.Device, revoked map[string]bool, id string, alias bool) bool {
	if d.Kind == device.DeviceKindHostedService {
		return false
	}
	if alias {
		return d.Active && !revoked[string(d.SigningPub)] && d.CloudID == id
	}
	return d.ID == id
}

func teammateDeviceConsistent(d device.Device, revoked map[string]bool, match device.Device, found bool) bool {
	if !d.Active || revoked[string(d.SigningPub)] || len(d.SigningPub) != ed25519.PublicKeySize {
		return false
	}
	if !found {
		return true
	}
	return match.ID == d.ID && bytes.Equal(match.SigningPub, d.SigningPub) && bytes.Equal(match.SealingPub, d.SealingPub)
}
