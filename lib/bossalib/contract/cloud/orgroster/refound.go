package orgroster

import (
	"errors"
	"fmt"
)

var (
	// ErrInvalidRefound reports a refound entry that is not signed by the
	// organization's only member from a device their latest device-roster
	// reset added.
	ErrInvalidRefound = errors.New("orgroster: invalid refound entry")
	// ErrUntrustedRefound reports a roster that a refound moved into a new
	// epoch the verifier's pinned head has not trusted.
	ErrUntrustedRefound = errors.New("orgroster: roster was re-founded and the new epoch is not trusted")
)

// Refound describes the latest refound entry on a verified roster.
//
// A refound starts a new epoch of an organization roster after its only
// member reset their device roster: every device that signed the earlier
// entries was revoked by that reset, so those entries are replayed for their
// hash links and membership rules only. The refound is valid only when the
// organization had exactly one active member, that member signs it as its
// subject and admin, and the signing device is active on their roster at or
// after its latest trusted reset. A shared organization is never re-founded.
type Refound struct {
	Seq       uint64
	Hash      [32]byte
	CreatedAt uint64
	UserID    string
	DeviceID  string
	// Pending reports that the verifier's pinned head is below the refound,
	// so the roster projects no members until the new epoch is trusted.
	Pending bool
}

// Head returns the roster head at this refound. Trusting the new epoch means
// verifying again pinned at this head.
func (r Refound) Head() Head {
	return Head{Seq: r.Seq, Hash: r.Hash}
}

// PendingRefound returns the latest refound when the verifier's pinned head
// has not trusted it.
func (r *Roster) PendingRefound() (Refound, bool) {
	if r.refound == nil || !r.refound.Pending {
		return Refound{}, false
	}
	return *r.refound, true
}

// RequireTrusted returns ErrUntrustedRefound while a refound is pending.
func (r *Roster) RequireTrusted() error {
	if pending, ok := r.PendingRefound(); ok {
		return &VerificationError{Seq: pending.Seq, Err: ErrUntrustedRefound, Detail: "re-founded by " + pending.UserID}
	}
	return nil
}

// VerifyAsMember verifies the roster as memberUserID's own client does.
//
// A refound past the pinned head is the same pending epoch as the device
// roster reset behind it: memberUserID trusts it only when they signed it,
// which Verify accepted only from a device their own trusted roster lists
// at or after its latest reset. So a person trusts both epochs with one
// decision, the reset fingerprint. A refound by anyone else stays untrusted.
func VerifyAsMember(organizationID string, records []Record, pinned *Head, rosters UserRosters, memberUserID string) (*Roster, error) {
	roster, err := verify(organizationID, records, pinned, rosters, true, memberUserID)
	if err != nil {
		return nil, err
	}
	if err := roster.RequireTrusted(); err != nil {
		return nil, err
	}
	return roster, nil
}

// Replay projects a chain's membership from its hash links and rules alone,
// without checking any signature. It decides whether a roster can be
// re-founded, never whether it can be trusted.
func Replay(organizationID string, records []Record) (*Roster, error) {
	if organizationID == "" {
		return nil, &VerificationError{Seq: 0, Err: ErrWrongOrganization, Detail: "empty organization_id"}
	}
	if len(records) == 0 {
		return nil, &VerificationError{Seq: 0, Err: ErrEmptyChain, Detail: "no records"}
	}
	state := newVerifyState(len(records))
	var prevHash [32]byte
	for i, rec := range records {
		seq := uint64(i)
		entry, err := decodeAndCheckLink(organizationID, seq, prevHash, rec)
		if err != nil {
			return nil, err
		}
		if err := state.apply(entry, rec, nil, applyReplayOnly); err != nil {
			return nil, err
		}
		prevHash = EntryHash(rec.Entry)
	}
	return &Roster{
		organizationID: organizationID,
		head:           Head{Seq: uint64(len(records) - 1), Hash: prevHash},
		members:        state.active,
	}, nil
}

// latestRefound returns the seq of the last refound entry at or after
// startSeq, unless any earlier record in records[startSeq:epochStart] fails
// decodeRaw or has an unknown kind (which would abort verification before
// reaching the refound and must not skip preceding signature checks).
func latestRefound(records []Record, startSeq uint64) (uint64, bool) {
	epochStart := uint64(0)
	hasRefound := false
	for seq := uint64(len(records)); seq > startSeq; seq-- {
		entry, err := Decode(records[seq-1].Entry)
		if err == nil && entry.Kind == KindRefound {
			epochStart = seq - 1
			hasRefound = true
			break
		}
	}
	if !hasRefound {
		return 0, false
	}
	for seq := startSeq; seq < epochStart; seq++ {
		entry, err := decodeRaw(records[seq].Entry)
		if err != nil || !isKnownKind(entry.Kind) {
			return 0, false
		}
	}
	return epochStart, true
}

func (s *verifyState) applyRefound(entry Entry, rec Record, rosters UserRosters, checkSig bool) error {
	if entry.Subject.Role != RoleAdmin || entry.SignerUserID != entry.Subject.UserID {
		return &VerificationError{Seq: entry.Seq, Err: ErrInvalidRefound, Detail: "a refound names its own signer as admin"}
	}
	if len(s.active) != 1 {
		return &VerificationError{Seq: entry.Seq, Err: ErrInvalidRefound, Detail: fmt.Sprintf("organization has %d active members, want 1", len(s.active))}
	}
	if _, sole := s.active[entry.SignerUserID]; !sole {
		return &VerificationError{Seq: entry.Seq, Err: ErrInvalidRefound, Detail: fmt.Sprintf("signer %q is not the organization's only member", entry.SignerUserID)}
	}
	var root [32]byte
	copy(root[:], entry.Subject.RosterRoot)
	if checkSig {
		if s.rejectUntrustedRefound && (s.trustRefoundBy == "" || entry.SignerUserID != s.trustRefoundBy) {
			return &VerificationError{Seq: entry.Seq, Err: ErrUntrustedRefound, Detail: "re-founded by " + entry.SignerUserID}
		}
		userRoster, dev, err := verifySignerDevice(entry.Seq, rosters, entry.SignerUserID, root, entry.SignerDeviceID, rec)
		if err != nil {
			return err
		}
		if epoch := userRoster.EpochStart(); epoch == 0 || dev.AddedSeq < epoch {
			return &VerificationError{
				Seq:    entry.Seq,
				Err:    ErrInvalidRefound,
				Detail: fmt.Sprintf("device %q was not added by or after a trusted reset of %q", entry.SignerDeviceID, entry.SignerUserID),
			}
		}
	}
	s.active = map[string]Member{entry.Subject.UserID: {UserID: entry.Subject.UserID, Role: RoleAdmin, RosterRoot: root}}
	s.adminCount = 1
	return nil
}
