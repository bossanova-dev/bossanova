package upstream

import (
	"context"
	"errors"
	"time"

	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	org "github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
)

func (s *OrganizationRosterSync) fetch(ctx context.Context, id string) (domain.OrganizationRosterSnapshot, error) {
	out := domain.OrganizationRosterSnapshot{Members: make(map[string]domain.DeviceRosterSnapshot)}
	entries, err := s.Client.ListOrganizationRosterEntries(ctx, authenticatedRequest(&pb.ListOrganizationRosterEntriesRequest{OrganizationId: id}, s.Token()))
	if err != nil {
		return out, err
	}
	head := entries.Msg.GetHead()
	if head == nil && len(entries.Msg.Entries) == 0 {
		return out, errRosterNotFounded
	}
	if head == nil || head.OrganizationId != id || len(head.EntryHash) != 32 {
		return out, errors.New("invalid organization roster head")
	}
	out.Head = &domain.DeviceRosterHead{Seq: head.Seq, EntryHash: [32]byte(head.EntryHash), VerifiedAt: time.Now().UTC()}
	for _, r := range entries.Msg.Entries {
		if r == nil {
			return out, errors.New("missing organization roster entry")
		}
		out.Records = append(out.Records, domain.SignedRosterRecord{Entry: r.Entry, Signature: r.Signature})
	}
	members, err := s.Client.ListOrganizationMemberRosters(ctx, authenticatedRequest(&pb.ListOrganizationMemberRostersRequest{OrganizationId: id}, s.Token()))
	if err != nil {
		return out, err
	}
	if members.Header().Get(org.MemberDeviceRevocationHeader) != "1" {
		return out, errors.New("server lacks member-device revocation notifications")
	}
	seen := make(map[string]bool)
	for _, member := range members.Msg.Rosters {
		if member == nil || member.UserId == "" {
			return out, errors.New("missing member roster identity")
		}
		if seen[member.UserId] {
			return out, errors.New("duplicate member roster")
		}
		seen[member.UserId] = true
		if member.Head == nil && len(member.Entries) == 0 {
			continue
		}
		snapshot, err := decodeMemberRoster(member)
		if err != nil {
			return out, err
		}
		out.Members[member.UserId] = snapshot
	}
	return out, nil
}

func decodeMemberRoster(member *pb.OrganizationMemberRoster) (domain.DeviceRosterSnapshot, error) {
	out := domain.DeviceRosterSnapshot{}
	head := member.GetHead()
	if head == nil || len(head.EntryHash) != 32 {
		return out, errors.New("invalid member roster head")
	}
	out.Head = &domain.DeviceRosterHead{Seq: head.Seq, EntryHash: [32]byte(head.EntryHash), VerifiedAt: time.Now().UTC()}
	for _, r := range member.Entries {
		if r == nil {
			return out, errors.New("missing member roster entry")
		}
		decoded, err := device.DecodeUnverified(r.Entry)
		if err != nil {
			return out, err
		}
		hash := device.EntryHash(r.Entry)
		if decoded.Seq != r.Seq || len(r.EntryHash) != 32 || [32]byte(r.EntryHash) != hash {
			return out, errors.New("member roster metadata mismatch")
		}
		out.Entries = append(out.Entries, domain.DeviceRosterEntry{Seq: decoded.Seq, Entry: r.Entry, Signature: r.Signature, EntryHash: hash, CreatedAt: time.Unix(int64(decoded.CreatedAt), 0).UTC()})
	}
	return out, nil
}
