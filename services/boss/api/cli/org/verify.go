package org

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type memberCandidate struct {
	msg       *pb.OrganizationMemberRoster
	duplicate bool
}

type snapshot struct {
	roster            *orgroster.Roster
	records           []orgroster.Record
	candidates        map[string]memberCandidate
	users             map[string]*device.Roster
	fingerprints      map[string]string
	trust             *trustState
	hasUnknownOrgKind bool
}

func (s *snapshot) UserRoster(user string, root [32]byte) (*device.Roster, error) {
	if r := s.users[user]; r != nil {
		if r.GenesisHash() != root {
			return nil, orgroster.ErrRosterUnavailable
		}
		return r, nil
	}
	cand, ok := s.candidates[user]
	if !ok {
		return nil, orgroster.ErrRosterUnavailable
	}
	if cand.duplicate {
		return nil, errors.New("duplicate member roster")
	}
	if cand.msg == nil || len(cand.msg.Entries) == 0 || cand.msg.Entries[0] == nil {
		return nil, orgroster.ErrRosterUnavailable
	}
	// Bind genesis to the organization-pinned root before device.Verify so an
	// unbound or substituted roster cannot spoof device.ErrUnknownEntryKind.
	if device.EntryHash(cand.msg.Entries[0].Entry) != root {
		return nil, orgroster.ErrRosterUnavailable
	}
	if s.trust != nil && s.trust.owner != nil && user == s.trust.owner.UserScope() && root != s.trust.owner.GenesisHash() {
		return nil, errors.New("organization owner root mismatch")
	}
	var pinned *device.Head
	if s.trust != nil {
		if head, ok := s.trust.members[user]; ok {
			pinned = &head
		}
	}
	allowUnpinnedReset := !s.hasUnknownOrgKind && (s.trust == nil || s.trust.expected == nil)
	roster, fingerprint, err := verifyMemberWithPolicy(cand.msg, pinned, allowUnpinnedReset)
	if err != nil {
		return nil, fmt.Errorf("verify member %q: %w", user, err)
	}
	if roster.GenesisHash() != root {
		return nil, orgroster.ErrRosterUnavailable
	}
	s.users[user] = roster
	s.fingerprints[user] = fingerprint
	return roster, nil
}

func (s *snapshot) verifyCandidateByFingerprint(user, expected string) (*device.Roster, error) {
	const mismatch = "member roster fingerprint does not match --fingerprint; compare the root device fingerprint on the member's trusted device"
	if expected == "" {
		return nil, errors.New(mismatch)
	}
	cand, ok := s.candidates[user]
	if !ok {
		return nil, errors.New(mismatch)
	}
	if cand.duplicate {
		return nil, errors.New("duplicate member roster")
	}
	if cand.msg == nil || len(cand.msg.Entries) == 0 || cand.msg.Entries[0] == nil {
		return nil, errors.New(mismatch)
	}
	genesis, err := device.DecodeUnverified(cand.msg.Entries[0].Entry)
	if err != nil {
		return nil, fmt.Errorf("verify member %q: %w", user, err)
	}
	if genesis.Kind != device.KindGenesis {
		return nil, errors.New(mismatch)
	}
	fp, err := device.Fingerprint(genesis.SigningPub, genesis.SealingPub)
	if err != nil {
		return nil, fmt.Errorf("verify member %q: %w", user, err)
	}
	if !strings.EqualFold(expected, fp) {
		return nil, errors.New(mismatch)
	}
	return s.UserRoster(user, device.EntryHash(cand.msg.Entries[0].Entry))
}

func load(ctx context.Context, client Client, id string, trust *trustState) (*snapshot, error) {
	entries, err := client.ListOrganizationRosterEntries(ctx, id)
	if err != nil {
		return nil, err
	}
	members, err := client.ListOrganizationMemberRosters(ctx, id)
	if err != nil {
		return nil, err
	}
	if entries == nil || members == nil {
		return nil, errors.New("missing roster response")
	}
	s := &snapshot{
		candidates:   make(map[string]memberCandidate, len(members.Rosters)),
		users:        make(map[string]*device.Roster),
		fingerprints: make(map[string]string),
		trust:        trust,
	}
	for _, member := range members.Rosters {
		if member == nil || member.UserId == "" {
			continue
		}
		if member.Head == nil && len(member.Entries) == 0 {
			continue
		}
		if _, ok := s.candidates[member.UserId]; ok {
			s.candidates[member.UserId] = memberCandidate{duplicate: true}
			continue
		}
		s.candidates[member.UserId] = memberCandidate{msg: member}
	}
	for _, r := range entries.Entries {
		if r == nil {
			return nil, errors.New("missing organization roster entry")
		}
		s.records = append(s.records, orgroster.Record{Entry: r.Entry, Signature: r.Signature})
	}
	s.hasUnknownOrgKind = hasUnknownOrgEntryKind(s.records)
	if len(s.records) == 0 {
		if trust.head != nil {
			return nil, orgroster.ErrRollback
		}
		if entries.Head != nil {
			return nil, errors.New("organization roster head without entries")
		}
		return s, nil
	}
	pinned, err := s.verificationHead()
	if err != nil {
		return nil, err
	}
	s.roster, err = orgroster.VerifyAsMember(id, s.records, pinned, s, trust.memberUserID())
	if err != nil {
		return nil, err
	}
	head := s.roster.Head()
	if entries.Head == nil || entries.Head.OrganizationId != id || entries.Head.Seq != head.Seq || !bytes.Equal(entries.Head.EntryHash, head.Hash[:]) {
		return nil, errors.New("organization roster head mismatch")
	}
	if err = s.verifyMemberRoots(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *snapshot) verificationHead() (*orgroster.Head, error) {
	pinned := s.trust.head
	if s.trust.expected == nil {
		return pinned, nil
	}
	if pinned != nil {
		if uint64(len(s.records)) <= pinned.Seq {
			return nil, orgroster.ErrRollback
		}
		if orgroster.EntryHash(s.records[pinned.Seq].Entry) != pinned.Hash {
			return nil, orgroster.ErrFork
		}
	}
	for seq, record := range s.records {
		if orgroster.EntryHash(record.Entry) == *s.trust.expected {
			return &orgroster.Head{Seq: uint64(seq), Hash: *s.trust.expected}, nil
		}
	}
	return nil, errors.New("organization roster does not match the independently obtained --head")
}

func (s *snapshot) verifyMemberRoots() error {
	for _, member := range s.roster.Members() {
		if _, ok := s.candidates[member.UserID]; !ok {
			continue
		}
		if _, err := s.UserRoster(member.UserID, member.RosterRoot); err != nil {
			return fmt.Errorf("verify organization member %q: %w", member.UserID, err)
		}
	}
	return nil
}

func hasUnknownOrgEntryKind(records []orgroster.Record) bool {
	for _, rec := range records {
		if _, err := orgroster.Decode(rec.Entry); errors.Is(err, orgroster.ErrUnknownEntryKind) {
			return true
		}
	}
	return false
}

func verifyMember(member *pb.OrganizationMemberRoster, pinned *device.Head) (*device.Roster, string, error) {
	return verifyMemberWithPolicy(member, pinned, true)
}

func verifyMemberWithPolicy(member *pb.OrganizationMemberRoster, pinned *device.Head, allowUnpinnedReset bool) (*device.Roster, string, error) {
	var records []device.Record
	for _, r := range member.Entries {
		if r == nil {
			return nil, "", errors.New("missing device roster entry")
		}
		decoded, err := device.DecodeUnverified(r.Entry)
		if err != nil {
			return nil, "", err
		}
		hash := device.EntryHash(r.Entry)
		if r.Seq != decoded.Seq || !bytes.Equal(r.EntryHash, hash[:]) {
			return nil, "", errors.New("device roster metadata mismatch")
		}
		records = append(records, device.Record{Entry: r.Entry, Signature: r.Signature})
	}
	var roster *device.Roster
	var err error
	if pinned != nil || len(records) == 0 {
		roster, err = device.Verify(member.UserId, records, pinned)
	} else {
		// Pin to the member's genesis first so a server-appended self-signed
		// reset followed by an unknown entry kind fails closed instead of
		// returning device.ErrUnknownEntryKind.
		genesisPin := device.Head{Seq: 0, Hash: device.EntryHash(records[0].Entry)}
		roster, err = device.Verify(member.UserId, records, &genesisPin)
		if err == nil && allowUnpinnedReset {
			if _, pending := roster.PendingReset(); pending {
				roster, err = device.Verify(member.UserId, records, nil)
			}
		}
	}
	if err != nil {
		return nil, "", err
	}
	head := roster.Head()
	if member.Head == nil || member.Head.Seq != head.Seq || !bytes.Equal(member.Head.EntryHash, head.Hash[:]) {
		return nil, "", errors.New("device roster head mismatch")
	}
	genesis, err := device.Decode(records[0].Entry)
	if err != nil {
		return nil, "", err
	}
	fingerprint, err := device.Fingerprint(genesis.SigningPub, genesis.SealingPub)
	return roster, fingerprint, err
}

// memberUserID is the user whose own refound this CLI trusts once their
// roster trusted the reset behind it.
func (t *trustState) memberUserID() string {
	if t == nil || t.owner == nil {
		return ""
	}
	return t.owner.UserScope()
}
