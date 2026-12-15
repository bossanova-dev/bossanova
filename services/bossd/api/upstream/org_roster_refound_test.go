package upstream

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"testing"

	"connectrpc.com/connect"
	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	org "github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// refoundingCloud is bosso holding a roster founded before the owner's reset.
// It appends any entry that extends its head.
type refoundingCloud struct{ *foundingCloud }

func (c refoundingCloud) AppendOrganizationRosterEntry(_ context.Context, req *connect.Request[pb.AppendOrganizationRosterEntryRequest]) (*connect.Response[pb.AppendOrganizationRosterEntryResponse], error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, err := org.Decode(req.Msg.Entry)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	head := org.EntryHash(c.records[len(c.records)-1].Entry)
	if entry.Seq != uint64(len(c.records)) || !bytes.Equal(req.Msg.ExpectedPrevHash, head[:]) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("organization roster head mismatch"))
	}
	c.appends++
	c.records = append(c.records, org.Record{Entry: req.Msg.Entry, Signature: req.Msg.Signature})
	return connect.NewResponse(&pb.AppendOrganizationRosterEntryResponse{}), nil
}

// epochSigner signs as the daemon whose device a reset added.
type epochSigner struct {
	key      ed25519.PrivateKey
	roster   *device.Roster
	deviceID string
}

func (s epochSigner) SignOrganizationEntry(_ context.Context, raw []byte) (org.Record, error) {
	entry, err := org.Decode(raw)
	if err != nil {
		return org.Record{}, err
	}
	root := s.roster.GenesisHash()
	entry.SignerUserID, entry.SignerDeviceID = s.roster.UserScope(), s.deviceID
	entry.Subject = org.Subject{UserID: entry.SignerUserID, Role: org.RoleAdmin, RosterRoot: root[:]}
	return org.Sign(entry, s.key)
}

// resetOwnerFixture is an owner whose every device a reset revoked, with a
// roster their old device founded and a daemon of the new epoch.
func resetOwnerFixture(t *testing.T, organization *pb.Organization, shared bool) (refoundingCloud, *OrganizationRosterSync, *device.Roster) {
	t.Helper()
	oldKey, before, beforeWire := organizationSyncUser(t, "owner", 41)
	_, teammate, teammateWire := organizationSyncUser(t, "teammate", 42)
	newKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{43}, 32))
	newID, err := device.DeviceID(newKey.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	genesis := before.Head()
	reset, err := device.Sign(device.Entry{UserScope: "owner", Seq: 1, PrevHash: genesis.Hash[:], Kind: device.KindReset, DeviceID: newID, DeviceKind: device.DeviceKindDaemon, SigningPub: newKey.Public().(ed25519.PublicKey), Signer: newID, CreatedAt: 2}, newKey)
	if err != nil {
		t.Fatal(err)
	}
	first := beforeWire.Entries[0]
	after, err := device.Verify("owner", []device.Record{{Entry: first.Entry, Signature: first.Signature}, reset}, nil)
	if err != nil {
		t.Fatal(err)
	}
	head, resetHash := after.Head(), device.EntryHash(reset.Entry)
	ownerWire := &pb.OrganizationMemberRoster{UserId: "owner", Entries: []*pb.DeviceRosterEntry{first, {Seq: 1, Entry: reset.Entry, Signature: reset.Signature, EntryHash: resetHash[:]}}, Head: &pb.DeviceRosterHead{Seq: head.Seq, EntryHash: head.Hash[:]}}

	root := before.GenesisHash()
	oldID := before.Devices()[0].ID
	found, err := org.Sign(org.Entry{OrganizationID: "org", Kind: org.KindFound, Subject: org.Subject{UserID: "owner", Role: org.RoleAdmin, RosterRoot: root[:]}, CreatedAt: 1, SignerUserID: "owner", SignerDeviceID: oldID}, oldKey)
	if err != nil {
		t.Fatal(err)
	}
	members := []*pb.OrganizationMemberRoster{ownerWire}
	records := []org.Record{found}
	if shared {
		foundHash := org.EntryHash(found.Entry)
		teammateRoot := teammate.GenesisHash()
		add, err := org.Sign(org.Entry{OrganizationID: "org", Seq: 1, PrevHash: foundHash[:], Kind: org.KindAddMember, Subject: org.Subject{UserID: "teammate", Role: org.RoleMember, RosterRoot: teammateRoot[:]}, CreatedAt: 1, SignerUserID: "owner", SignerDeviceID: oldID}, oldKey)
		if err != nil {
			t.Fatal(err)
		}
		records = append(records, add)
		members = append(members, teammateWire)
	}
	cloud := refoundingCloud{&foundingCloud{organization: organization, owners: []string{"owner"}, members: members, records: records}}
	daemon := foundingDaemons(t, cloud, epochSigner{key: newKey, roster: after, deviceID: newID}, after)
	return cloud, daemon(), after
}

func TestOrgRosterSyncRefoundsSoleOwnersRosterAfterReset_DeviceRoster_AC303603(t *testing.T) {
	cloud, sync, owner := resetOwnerFixture(t, ownedOrganization(1), false)
	if err := sync.Sync(t.Context()); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if records, appends := cloud.state(); records != 2 || appends != 1 {
		t.Fatalf("refound wrote %d records in %d appends, want the founding plus one refound", records, appends)
	}
	if problems := sync.Problems(); len(problems) != 0 {
		t.Fatalf("re-founded roster still reports problems: %+v", problems)
	}
	if err := sync.Sync(t.Context()); err != nil {
		t.Fatalf("second Sync: %v", err)
	}
	if _, appends := cloud.state(); appends != 1 {
		t.Fatalf("a re-founded roster was re-founded again (%d appends)", appends)
	}
	rosters := org.UserRostersFunc(func(string, [32]byte) (*device.Roster, error) { return owner, nil })
	roster, err := org.Verify("org", cloud.records, nil, rosters)
	if err != nil {
		t.Fatalf("a fresh client cannot verify the new epoch: %v", err)
	}
	if role, _, active := roster.Role("owner"); !active || role != org.RoleAdmin || len(roster.Members()) != 1 {
		t.Fatalf("new epoch members = %+v, want the owner as only admin", roster.Members())
	}
	foundHead := org.Head{Seq: 0, Hash: org.EntryHash(cloud.records[0].Entry)}
	if pinned, err := org.Verify("org", cloud.records, &foundHead, rosters); err != nil || pinned.RequireTrusted() == nil {
		t.Fatalf("a client pinned before the reset must see the refound pending, got err %v", err)
	}
}

func TestOrgRosterSyncNeverRefoundsASharedRoster_DeviceRoster_AC303603(t *testing.T) {
	cases := map[string]struct {
		organization *pb.Organization
		shared       bool
	}{
		"roster with another member":       {organization: ownedOrganization(1), shared: true},
		"organization with another member": {organization: ownedOrganization(2), shared: false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			cloud, sync, _ := resetOwnerFixture(t, tc.organization, tc.shared)
			if err := sync.Sync(t.Context()); err == nil {
				t.Fatal("a roster signed only by revoked devices verified")
			}
			if _, appends := cloud.state(); appends != 0 {
				t.Fatalf("a shared roster was re-founded (%d appends)", appends)
			}
			if problems := sync.Problems(); len(problems) != 1 {
				t.Fatalf("problems = %+v, want the unverified roster reported", problems)
			}
		})
	}
}
