package org

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/recurser/boss/api/cli/cliutil"
	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

type savedPin struct {
	Head    *orgroster.Head
	Members map[string]device.Head
}

type trustState struct {
	head     *orgroster.Head
	members  map[string]device.Head
	signer   Signer
	scope    string
	owner    *device.Roster
	expected *[32]byte
}

func (g *group) load(cmd *cobra.Command, client Client, id string) (*snapshot, error) {
	return g.loadWithHead(cmd, client, id, nil)
}

func (g *group) loadWithHead(cmd *cobra.Command, client Client, id string, expected *[32]byte) (*snapshot, error) {
	signer, err := g.signer(cmd)
	if err != nil {
		return nil, err
	}
	local, err := signer.ListRosterDevices(cmd.Context())
	if err != nil {
		return nil, err
	}
	memberRosters, err := client.ListOrganizationMemberRosters(cmd.Context(), id)
	if err != nil {
		return nil, err
	}
	own, err := localOwner(memberRosters, local)
	if err != nil {
		return nil, err
	}
	root := own.GenesisHash()
	scope, err := json.Marshal([]any{cliutil.CloudURL(cmd), id, own.UserScope(), root})
	if err != nil {
		return nil, err
	}
	trust := &trustState{members: make(map[string]device.Head), signer: signer, scope: string(scope), owner: own, expected: expected}
	if err = trust.restore(cmd.Context()); err != nil {
		return nil, err
	}
	if head, ok := trust.members[own.UserScope()]; !ok || head.Seq < own.Head().Seq {
		trust.members[own.UserScope()] = own.Head()
	}
	state, err := load(cmd.Context(), client, id, trust)
	if err != nil {
		return nil, err
	}
	if err = state.authenticate(expected); err != nil {
		return nil, err
	}
	// An explicit head is pinned only once the daemon accepts it too.
	if expected == nil {
		if err = state.remember(cmd.Context()); err != nil {
			return nil, err
		}
	}
	return state, nil
}

func (g *group) trustHead(cmd *cobra.Command, _ []string) error {
	value, _ := cmd.Flags().GetString("head")
	raw, err := hex.DecodeString(value)
	if err != nil || len(raw) != 32 {
		return errors.New("--head must be the full 64-character roster head hash obtained from an existing admin's trusted list output")
	}
	client, err := g.cloud(cmd)
	if err != nil {
		return err
	}
	id, err := cliutil.ResolveOrganizationID(cmd, client)
	if err != nil {
		return err
	}
	expected := [32]byte(raw)
	state, err := g.loadWithHead(cmd, client, id, &expected)
	if err != nil {
		return err
	}
	// The daemon keeps its own anchor: it verifies the chain again and
	// refuses a head that does not list its owner.
	if _, err = state.trust.signer.TrustOrganizationRosterHead(cmd.Context(), id, expected); err != nil {
		return fmt.Errorf("daemon did not trust the organization roster: %w", err)
	}
	if err = state.remember(cmd.Context()); err != nil {
		return err
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Trusted organization roster %s at sequence %d\n", tableText(id), state.roster.Head().Seq)
	return err
}

func (s *snapshot) authenticate(expected *[32]byte) error {
	if expected == nil {
		return s.authenticateOwner()
	}
	// Like the daemon, accept any entry of the verified chain: an anchor
	// followed by later entries is still the history the chain extends.
	if s.roster == nil || !s.hasEntry(*expected) {
		return errors.New("organization roster does not match the independently obtained --head")
	}
	_, root, active := s.roster.Role(s.trust.owner.UserScope())
	if !active || root != s.trust.owner.GenesisHash() {
		return errors.New("verified local owner is not an active member of this organization roster")
	}
	return nil
}

func (s *snapshot) hasEntry(hash [32]byte) bool {
	for _, record := range s.records {
		if orgroster.EntryHash(record.Entry) == hash {
			return true
		}
	}
	return false
}

func (s *snapshot) authenticateOwner() error {
	if s.roster == nil {
		return nil
	}
	own := s.trust.owner
	if _, root, active := s.roster.Role(own.UserScope()); active && root != own.GenesisHash() {
		return errors.New("organization owner root mismatch")
	}
	if s.trust.head != nil {
		return nil
	}
	for _, record := range s.records {
		entry, err := orgroster.Decode(record.Entry)
		if err != nil || entry.SignerUserID != own.UserScope() {
			continue
		}
		for _, signer := range own.Devices() {
			if signer.ID == entry.SignerDeviceID && signer.Active && len(signer.SigningPub) == ed25519.PublicKeySize && ed25519.Verify(signer.SigningPub, record.Entry, record.Signature) {
				return nil
			}
		}
	}
	return errors.New("organization roster lacks a locally authenticated owner endorsement; obtain its head from an existing admin's trusted list output and run boss org roster trust --head <hash>")
}

func localOwner(members *pb.ListOrganizationMemberRostersResponse, local *pb.ListRosterDevicesResponse) (*device.Roster, error) {
	if members == nil || local == nil || len(local.HeadHash) != 32 || local.OwnDeviceId == "" {
		return nil, errors.New("verified local owner roster unavailable")
	}
	localHead := device.Head{Seq: local.HeadSeq, Hash: [32]byte(local.HeadHash)}
	for _, member := range members.Rosters {
		if member == nil || member.Head == nil || member.Head.Seq != local.HeadSeq || !bytes.Equal(member.Head.EntryHash, local.HeadHash) {
			continue
		}
		roster, _, err := verifyMember(member, &localHead)
		if err != nil {
			return nil, err
		}
		if _, active := roster.Active(local.OwnDeviceId); active {
			return roster, nil
		}
	}
	return nil, errors.New("cloud owner roster does not match the local daemon's verified head")
}

func (t *trustState) restore(ctx context.Context) error {
	rows, err := t.signer.ListOrganizationRosterPins(ctx, t.scope)
	if err != nil {
		return err
	}
	for _, raw := range rows {
		var pin savedPin
		if err = json.Unmarshal(raw, &pin); err != nil {
			return err
		}
		if pin.Head != nil {
			if t.head != nil && t.head.Seq == pin.Head.Seq && t.head.Hash != pin.Head.Hash {
				return orgroster.ErrFork
			}
			if t.head == nil || t.head.Seq < pin.Head.Seq {
				t.head = pin.Head
			}
		}
		for user, head := range pin.Members {
			old, ok := t.members[user]
			if ok && old.Seq == head.Seq && old.Hash != head.Hash {
				return errors.New("conflicting trusted member roster heads")
			}
			if !ok || old.Seq < head.Seq {
				t.members[user] = head
			}
		}
	}
	return nil
}

func (s *snapshot) remember(ctx context.Context) error {
	if s.roster == nil {
		return nil
	}
	head := s.roster.Head()
	pin := savedPin{Head: &head, Members: make(map[string]device.Head)}
	for user, roster := range s.users {
		pin.Members[user] = roster.Head()
	}
	raw, err := json.Marshal(pin)
	if err != nil {
		return err
	}
	return s.trust.signer.AppendOrganizationRosterPin(ctx, s.trust.scope, raw)
}
