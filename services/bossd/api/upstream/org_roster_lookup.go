package upstream

import (
	"bytes"
	"crypto/ed25519"

	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
)

func (s *OrganizationRosterSync) findTeammateDevice(owner, id string, alias bool) (match device.Device, found, valid bool) {
	valid = true
	for _, v := range s.verified {
		if _, _, active := v.roster.Role(owner); !active {
			continue
		}
		for _, member := range v.roster.Members() {
			if member.UserID == owner {
				continue
			}
			match, found, valid = scanMemberDevices(v.members[member.UserID], s.revocations[member.UserID], id, alias, match, found, valid)
		}
	}
	return match, found, valid
}

func scanMemberDevices(
	r *device.Roster,
	revoked map[string]bool,
	id string,
	alias bool,
	match device.Device,
	found, valid bool,
) (device.Device, bool, bool) {
	if r == nil {
		return match, found, valid
	}
	for _, d := range r.Devices() {
		if !teammateDeviceMatches(d, revoked, id, alias) {
			continue
		}
		if !teammateDeviceConsistent(d, revoked, match, found) {
			valid = false
		}
		match, found = d, true
	}
	return match, found, valid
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
