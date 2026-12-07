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
			r := v.members[member.UserID]
			if member.UserID == owner || r == nil {
				continue
			}
			for _, d := range r.Devices() {
				matches := d.ID == id
				if alias {
					matches = d.Active && !s.revocations[member.UserID][string(d.SigningPub)] && d.CloudID == id
				}
				if !matches {
					continue
				}
				if !d.Active || s.revocations[member.UserID][string(d.SigningPub)] || len(d.SigningPub) != ed25519.PublicKeySize || (found && (match.ID != d.ID || !bytes.Equal(match.SigningPub, d.SigningPub) || !bytes.Equal(match.SealingPub, d.SealingPub))) {
					valid = false
				}
				match, found = d, true
			}
		}
	}
	return match, found, valid
}
