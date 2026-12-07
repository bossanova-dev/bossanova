package org

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type snapshot struct {
	roster       *orgroster.Roster
	records      []orgroster.Record
	users        map[string]*device.Roster
	fingerprints map[string]string
	trust        *trustState
}

func (s *snapshot) UserRoster(user string, root [32]byte) (*device.Roster, error) {
	r := s.users[user]
	if r == nil || r.GenesisHash() != root {
		return nil, orgroster.ErrRosterUnavailable
	}
	return r, nil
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
	s := &snapshot{users: make(map[string]*device.Roster), fingerprints: make(map[string]string), trust: trust}
	for _, member := range members.Rosters {
		if member == nil || member.UserId == "" {
			return nil, errors.New("missing member identity")
		}
		if _, ok := s.users[member.UserId]; ok {
			return nil, errors.New("duplicate member roster")
		}
		if member.Head == nil && len(member.Entries) == 0 {
			continue
		}
		var pinned *device.Head
		if head, ok := trust.members[member.UserId]; ok {
			pinned = &head
		}
		roster, fingerprint, err := verifyMember(member, pinned)
		if err != nil {
			return nil, fmt.Errorf("verify member %q: %w", member.UserId, err)
		}
		s.users[member.UserId] = roster
		s.fingerprints[member.UserId] = fingerprint
	}
	for _, r := range entries.Entries {
		if r == nil {
			return nil, errors.New("missing organization roster entry")
		}
		s.records = append(s.records, orgroster.Record{Entry: r.Entry, Signature: r.Signature})
	}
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
	s.roster, err = orgroster.Verify(id, s.records, pinned, s)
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
		if s.users[member.UserID] == nil {
			continue
		}
		if _, err := s.UserRoster(member.UserID, member.RosterRoot); err != nil {
			return fmt.Errorf("verify organization member %q: %w", member.UserID, err)
		}
	}
	return nil
}

func verifyMember(member *pb.OrganizationMemberRoster, pinned *device.Head) (*device.Roster, string, error) {
	var records []device.Record
	for _, r := range member.Entries {
		if r == nil {
			return nil, "", errors.New("missing device roster entry")
		}
		decoded, err := device.Decode(r.Entry)
		if err != nil {
			return nil, "", err
		}
		hash := device.EntryHash(r.Entry)
		if r.Seq != decoded.Seq || !bytes.Equal(r.EntryHash, hash[:]) {
			return nil, "", errors.New("device roster metadata mismatch")
		}
		records = append(records, device.Record{Entry: r.Entry, Signature: r.Signature})
	}
	roster, err := device.Verify(member.UserId, records, pinned)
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
