package upstream

import (
	"context"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect"
	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	org "github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/rs/zerolog/log"
)

// refoundIfOnlyMember re-founds the roster of an organization whose only
// member is this daemon's owner, after their device roster reset revoked
// every device that signed it. It reports whether it published a refound,
// so the caller verifies again.
//
// It refounds only when the owner may found the organization (its only
// owner, see foundability), the owner's roster carries a reset they
// trusted, this daemon's device belongs to that reset's epoch, the roster's
// only member is the owner, and no device of that epoch has re-founded it
// yet. Clients pinned below the refound hold it pending until they trust
// the reset (see org.VerifyAsMember).
func (s *OrganizationRosterSync) refoundIfOnlyMember(ctx context.Context, organization *pb.Organization) (bool, error) {
	scope := s.Owner()
	id := organization.GetId()
	// Another member would lose every device bound to the roster.
	if s.Signer == nil || s.OwnerRoster == nil || scope.UserID == "" || id == "" || organization.GetMemberCount() > 1 {
		return false, nil
	}
	own, err := s.OwnerRoster.VerifiedRoster(ctx)
	if err != nil || own == nil || own.UserScope() != scope.UserID || own.RequireTrusted() != nil || own.EpochStart() == 0 {
		return false, nil
	}
	if who, err := s.foundability(ctx, organization, scope.UserID); err != nil || who != foundable {
		return false, err
	}
	snapshot, err := s.fetch(ctx, id)
	if err != nil {
		return false, err
	}
	records := make([]org.Record, 0, len(snapshot.Records)+1)
	for _, r := range snapshot.Records {
		records = append(records, org.Record{Entry: r.Entry, Signature: r.Signature})
	}
	current, err := org.Replay(id, records)
	if err != nil {
		return false, err
	}
	if role, _, active := current.Role(scope.UserID); !active || role != org.RoleAdmin || len(current.Members()) != 1 || refoundInEpoch(records, own) {
		return false, nil
	}
	record, err := s.signRefound(ctx, id, current.Head(), records, own)
	if err != nil {
		return false, err
	}
	head := current.Head()
	_, err = s.Client.AppendOrganizationRosterEntry(ctx, authenticatedRequest(&pb.AppendOrganizationRosterEntryRequest{
		OrganizationId: id, Entry: record.Entry, Signature: record.Signature, ExpectedPrevHash: head.Hash[:],
	}, s.UserToken()))
	if connect.CodeOf(err) == connect.CodeFailedPrecondition {
		// Another daemon of this epoch moved the head first; verify again.
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("publish organization roster refound: %w", err)
	}
	log.Info().Str("organization_id", id).Uint64("seq", head.Seq+1).Msg("re-founded organization roster after this account's device roster reset")
	return true, nil
}

// signRefound signs a refound after head and verifies the extended chain
// locally before anything is published.
func (s *OrganizationRosterSync) signRefound(ctx context.Context, id string, head org.Head, records []org.Record, own *device.Roster) (org.Record, error) {
	raw, err := org.Encode(org.Entry{
		OrganizationID: id,
		Seq:            head.Seq + 1,
		PrevHash:       head.Hash[:],
		Kind:           org.KindRefound,
		Subject:        org.Subject{UserID: own.UserScope(), Role: org.RoleAdmin, RosterRoot: make([]byte, 32)},
		CreatedAt:      uint64(time.Now().Unix()),
		SignerUserID:   own.UserScope(),
		SignerDeviceID: "local-device",
	})
	if err != nil {
		return org.Record{}, err
	}
	record, err := s.Signer.SignOrganizationEntry(ctx, raw)
	if err != nil {
		return org.Record{}, fmt.Errorf("sign organization roster refound: %w", err)
	}
	roster, err := org.Verify(id, append(append([]org.Record(nil), records...), record), nil, org.UserRostersFunc(func(user string, root [32]byte) (*device.Roster, error) {
		if user != own.UserScope() || own.GenesisHash() != root {
			return nil, org.ErrRosterUnavailable
		}
		return own, nil
	}))
	if err != nil {
		return org.Record{}, fmt.Errorf("verify organization roster refound: %w", err)
	}
	if role, _, active := roster.Role(own.UserScope()); !active || role != org.RoleAdmin || len(roster.Members()) != 1 {
		return org.Record{}, errors.New("organization roster refound does not name this owner as its only admin")
	}
	return record, nil
}

// refoundInEpoch reports whether an active device of the owner's current
// epoch already re-founded the roster, so a failure is not the reset's.
func refoundInEpoch(records []org.Record, own *device.Roster) bool {
	epoch := own.EpochStart()
	for _, record := range records {
		entry, err := org.Decode(record.Entry)
		if err != nil || entry.Kind != org.KindRefound || entry.SignerUserID != own.UserScope() {
			continue
		}
		if dev, active := own.Active(entry.SignerDeviceID); active && dev.AddedSeq >= epoch {
			return true
		}
	}
	return false
}
