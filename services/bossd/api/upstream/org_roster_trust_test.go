package upstream

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	org "github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/contentkeys"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
)

// memberSync views the fixture organization from the teammate's own daemon: a
// member who never signed an organization roster entry.
func memberSync(t *testing.T) (*OrganizationRosterSync, *organizationSyncCloud, *organizationSyncStore, ed25519.PrivateKey) {
	t.Helper()
	owner, cloud, _, _, teammate := organizationSyncFixture(t)
	ownerKey, _, _ := organizationSyncUser(t, "owner", 41)
	store := &organizationSyncStore{snapshots: make(map[string]domain.OrganizationRosterSnapshot)}
	member := &OrganizationRosterSync{Client: owner.Client, Token: owner.Token, UserToken: owner.UserToken, Owner: func() deviceroster.Scope {
		return deviceroster.Scope{UserID: "teammate", AccountScope: "member-account"}
	}, OwnerRoster: organizationSyncOwner{teammate}, StoreForScope: func(string) OrganizationRosterStore { return store }}
	return member, cloud, store, ownerKey
}

func (s *organizationSyncCloud) ListRepoOrganizations(context.Context, *connect.Request[pb.ListRepoOrganizationsRequest]) (*connect.Response[pb.ListRepoOrganizationsResponse], error) {
	return connect.NewResponse(&pb.ListRepoOrganizationsResponse{}), nil
}

func organizationHead(records []org.Record) [32]byte {
	return org.EntryHash(records[len(records)-1].Entry)
}

func appendOrganizationEntry(t *testing.T, cloud *organizationSyncCloud, key ed25519.PrivateKey, entry org.Entry) {
	t.Helper()
	signer, err := device.DeviceID(key.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	prev := organizationHead(cloud.records)
	entry.OrganizationID, entry.Seq, entry.PrevHash, entry.SignerUserID, entry.SignerDeviceID, entry.CreatedAt = "org", uint64(len(cloud.records)), prev[:], "owner", signer, uint64(len(cloud.records)+1)
	record, err := org.Sign(entry, key)
	if err != nil {
		t.Fatal(err)
	}
	cloud.records = append(cloud.records, record)
}

func TestOrgRosterSyncMemberAcceptsAdminSignedRosterAfterTrustedHead(t *testing.T) {
	member, cloud, store, ownerKey := memberSync(t)
	ctx := t.Context()
	ownerDevice, err := device.DeviceID(ownerKey.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	if err := member.Sync(ctx); err == nil {
		t.Fatal("member accepted an organization roster with no trusted anchor")
	}
	if _, err := member.Get(ctx, ownerDevice); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unanchored admin authorized: %v", err)
	}
	if problems := member.Problems(); len(problems) != 1 || !strings.Contains(problems[0].Remedy, "boss org roster trust --org org") {
		t.Fatalf("unanchored problems = %+v, want the trust remedy", problems)
	}

	seq, err := member.TrustHead(ctx, "org", organizationHead(cloud.records))
	if err != nil {
		t.Fatalf("trust head: %v", err)
	}
	if problems := member.Problems(); len(problems) != 0 {
		t.Fatalf("problems after trust = %+v, want none", problems)
	}
	if seq != 1 || store.snapshots["org"].Anchor == nil || store.snapshots["org"].Anchor.Seq != 1 {
		t.Fatalf("anchor = %d %+v, want seq 1 stored by bossd", seq, store.snapshots["org"].Anchor)
	}
	approval, err := member.Get(ctx, ownerDevice)
	if err != nil || !approval.IsTeammate || approval.TeammateRole != string(org.RoleAdmin) {
		t.Fatalf("anchored admin = %+v, %v", approval, err)
	}
	if _, err := member.AdminSigningKey(ctx, "org", "owner", ownerDevice); err != nil {
		t.Fatalf("admin signing key: %v", err)
	}

	// Later admin-signed entries extend the anchor without the member signing.
	_, _, third := organizationSyncUser(t, "third", 43)
	cloud.members = append(cloud.members, third)
	root := sha256Root(t, third)
	appendOrganizationEntry(t, cloud, ownerKey, org.Entry{Kind: org.KindAddMember, Subject: org.Subject{UserID: "third", Role: org.RoleMember, RosterRoot: root[:]}})
	if err := member.Sync(ctx); err != nil {
		t.Fatalf("extension of trusted anchor rejected: %v", err)
	}
	if store.snapshots["org"].Head.Seq != 2 || store.snapshots["org"].Anchor.Seq != 1 {
		t.Fatalf("stored head %d anchor %d, want 2 and 1", store.snapshots["org"].Head.Seq, store.snapshots["org"].Anchor.Seq)
	}

	// The anchor survives a daemon restart.
	restarted := &OrganizationRosterSync{Client: member.Client, Token: member.Token, UserToken: member.UserToken, Owner: member.Owner, OwnerRoster: member.OwnerRoster, StoreForScope: member.StoreForScope}
	if err := restarted.Sync(ctx); err != nil {
		t.Fatalf("restart lost anchor: %v", err)
	}
	if _, err := restarted.Get(ctx, ownerDevice); err != nil {
		t.Fatalf("restarted member lost admin: %v", err)
	}
}

func sha256Root(t *testing.T, wire *pb.OrganizationMemberRoster) [32]byte {
	t.Helper()
	snapshot, err := decodeMemberRoster(wire)
	if err != nil {
		t.Fatal(err)
	}
	roster, err := verifyMemberRoster(wire.UserId, snapshot, domain.DeviceRosterSnapshot{})
	if err != nil {
		t.Fatal(err)
	}
	return roster.GenesisHash()
}

func TestOrgRosterTrustHeadRefusesUnanchoredChains(t *testing.T) {
	t.Run("head not on chain", func(t *testing.T) {
		member, _, store, _ := memberSync(t)
		if _, err := member.TrustHead(t.Context(), "org", [32]byte{1}); err == nil {
			t.Fatal("unknown head trusted")
		}
		if _, ok := store.snapshots["org"]; ok {
			t.Fatal("rejected trust stored a snapshot")
		}
	})
	t.Run("roster does not list the owner", func(t *testing.T) {
		member, cloud, store, _ := memberSync(t)
		cloud.records = cloud.records[:1]
		if _, err := member.TrustHead(t.Context(), "org", organizationHead(cloud.records)); err == nil {
			t.Fatal("trusted a roster that does not list this machine's owner")
		}
		if _, ok := store.snapshots["org"]; ok {
			t.Fatal("rejected trust stored a snapshot")
		}
	})
	t.Run("cloud replaces the anchored chain", func(t *testing.T) {
		member, cloud, _, _ := memberSync(t)
		if _, err := member.TrustHead(t.Context(), "org", organizationHead(cloud.records)); err != nil {
			t.Fatal(err)
		}
		attackerKey, attacker, attackerWire := organizationSyncUser(t, "attacker", 77)
		_, teammate, _ := organizationSyncUser(t, "teammate", 42)
		attackerRoot, teammateRoot := attacker.GenesisHash(), teammate.GenesisHash()
		signer := attacker.Devices()[0].ID
		found, err := org.Sign(org.Entry{OrganizationID: "org", Kind: org.KindFound, Subject: org.Subject{UserID: "attacker", Role: org.RoleAdmin, RosterRoot: attackerRoot[:]}, CreatedAt: 1, SignerUserID: "attacker", SignerDeviceID: signer}, attackerKey)
		if err != nil {
			t.Fatal(err)
		}
		prev := org.EntryHash(found.Entry)
		add, err := org.Sign(org.Entry{OrganizationID: "org", Seq: 1, PrevHash: prev[:], Kind: org.KindAddMember, Subject: org.Subject{UserID: "teammate", Role: org.RoleMember, RosterRoot: teammateRoot[:]}, CreatedAt: 2, SignerUserID: "attacker", SignerDeviceID: signer}, attackerKey)
		if err != nil {
			t.Fatal(err)
		}
		cloud.records = []org.Record{found, add}
		cloud.members = append(cloud.members, attackerWire)
		if err := member.Sync(t.Context()); err == nil {
			t.Fatal("forked chain accepted over the trusted anchor")
		}
		if _, err := member.Get(t.Context(), signer); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("attacker admin authorized: %v", err)
		}
	})
}

// TestMemberOnlyDaemonReceivesOrganizationContentKey covers a daemon whose
// owner is only a member: it anchors the admin-signed organization roster and
// opens the organization content key an admin minted for its device.
func TestMemberOnlyDaemonReceivesOrganizationContentKey(t *testing.T) {
	member, cloud, _, ownerKey := memberSync(t)
	ctx := t.Context()
	if _, err := member.TrustHead(ctx, "org", organizationHead(cloud.records)); err != nil {
		t.Fatalf("member trust: %v", err)
	}

	_, ownerRoster, _ := organizationSyncUser(t, "owner", 41)
	teammateKey, teammateRoster, _ := organizationSyncUser(t, "teammate", 42)
	rpc := member.Client
	orgID := "org"
	keySource := func(key ed25519.PrivateKey, roster *device.Roster, user string, seed byte) *ContentKeyRoster {
		sealing, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{seed}, 32))
		if err != nil {
			t.Fatal(err)
		}
		return &ContentKeyRoster{Roster: &staticOwnerRoster{roster: roster, scope: deviceroster.Scope{UserID: user, AccountScope: user}}, Client: rpc, Token: func() string { return "token" }, UserToken: func() string { return "user" }, SigningKey: key, SealingKey: sealing}
	}
	remote := newAtomicMemoryWrapRemote()
	admin := contentkeys.New(contentkeys.Config{Roster: keySource(ownerKey, ownerRoster, "owner", 41), Remote: remote})
	if err := admin.Sync(ctx); err != nil {
		t.Fatalf("admin mint: %v", err)
	}
	scope := contentkeys.Scope{Kind: contentkey.ScopeOrganization, ID: orgID}
	minted, ref, ok := admin.SealingKey(scope)
	if !ok {
		t.Fatal("admin did not mint an organization content key")
	}

	memberKeys := contentkeys.New(contentkeys.Config{Roster: keySource(teammateKey, teammateRoster, "teammate", 42), Remote: remote})
	if err := memberKeys.Sync(ctx); err != nil {
		t.Fatalf("member content key sync: %v", err)
	}
	got, ok := memberKeys.Key(ref)
	if !ok || !bytes.Equal(got, minted) {
		t.Fatal("member-only daemon did not receive the organization content key")
	}
	if _, memberRef, ok := memberKeys.SealingKey(scope); !ok || memberRef != ref {
		t.Fatalf("member sealing key = %+v %t, want %+v", memberRef, ok, ref)
	}
}

// resetOwnerRoster appends a self-signed reset to key's device to the
// fixture owner's served roster: anyone can sign one, bosso included.
func resetOwnerRoster(t *testing.T, cloud *organizationSyncCloud, key ed25519.PrivateKey) string {
	t.Helper()
	return resetServedRoster(t, cloud, 0, key)
}

// resetServedRoster appends a self-signed reset to key's device to the served
// roster at index i of cloud.members.
func resetServedRoster(t *testing.T, cloud *organizationSyncCloud, i int, key ed25519.PrivateKey) string {
	t.Helper()
	wire := cloud.members[i]
	id, err := device.DeviceID(key.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	head := wire.GetHead()
	rec, err := device.Sign(device.Entry{UserScope: wire.GetUserId(), Seq: head.GetSeq() + 1, PrevHash: head.GetEntryHash(), Kind: device.KindReset, DeviceID: id, DeviceKind: device.DeviceKindCLI, SigningPub: key.Public().(ed25519.PublicKey), Signer: id, CreatedAt: 2}, key)
	if err != nil {
		t.Fatal(err)
	}
	hash := device.EntryHash(rec.Entry)
	cloud.members[i] = &pb.OrganizationMemberRoster{UserId: wire.GetUserId(), Entries: append(append([]*pb.DeviceRosterEntry(nil), wire.GetEntries()...), &pb.DeviceRosterEntry{Seq: head.GetSeq() + 1, Entry: rec.Entry, Signature: rec.Signature, EntryHash: hash[:]}), Head: &pb.DeviceRosterHead{Seq: head.GetSeq() + 1, EntryHash: hash[:]}}
	return id
}

// TestOrgRosterTrustHeadRefusesAnchorSignedAfterReset covers a fingerprint
// check that cannot vouch for a reset key: an anchor whose signer's roster was
// reset is refused, so a forged reset cannot plant a cloud-made chain.
func TestOrgRosterTrustHeadRefusesAnchorSignedAfterReset(t *testing.T) {
	member, cloud, store, _ := memberSync(t)
	forger := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{77}, 32))
	_, owner, _ := organizationSyncUser(t, "owner", 41)
	_, teammate, _ := organizationSyncUser(t, "teammate", 42)
	ownerRoot, teammateRoot := owner.GenesisHash(), teammate.GenesisHash()
	found, err := org.Sign(org.Entry{OrganizationID: "org", Kind: org.KindFound, Subject: org.Subject{UserID: "owner", Role: org.RoleAdmin, RosterRoot: ownerRoot[:]}, CreatedAt: 1, SignerUserID: "owner", SignerDeviceID: resetOwnerRoster(t, cloud, forger)}, forger)
	if err != nil {
		t.Fatal(err)
	}
	cloud.records = []org.Record{found}
	appendOrganizationEntry(t, cloud, forger, org.Entry{Kind: org.KindAddMember, Subject: org.Subject{UserID: "teammate", Role: org.RoleMember, RosterRoot: teammateRoot[:]}})
	if _, err := member.TrustHead(t.Context(), "org", organizationHead(cloud.records)); err == nil {
		t.Fatal("trusted an anchor signed by a key only a device reset vouches for")
	}
	if _, ok := store.snapshots["org"]; ok {
		t.Fatal("rejected trust stored a snapshot")
	}
}

// TestOrgRosterTrustHeadRefusesAnchorSignedByKeyMissingFromServedRoster covers
// a served signer roster cut off before its reset: with no reset in view the
// anchor must still be signed by a device that roster lists.
func TestOrgRosterTrustHeadRefusesAnchorSignedByKeyMissingFromServedRoster(t *testing.T) {
	member, cloud, store, _ := memberSync(t)
	forger := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{77}, 32))
	forgerID, err := device.DeviceID(forger.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	_, owner, _ := organizationSyncUser(t, "owner", 41)
	_, teammate, _ := organizationSyncUser(t, "teammate", 42)
	ownerRoot, teammateRoot := owner.GenesisHash(), teammate.GenesisHash()
	found, err := org.Sign(org.Entry{OrganizationID: "org", Kind: org.KindFound, Subject: org.Subject{UserID: "owner", Role: org.RoleAdmin, RosterRoot: ownerRoot[:]}, CreatedAt: 1, SignerUserID: "owner", SignerDeviceID: forgerID}, forger)
	if err != nil {
		t.Fatal(err)
	}
	cloud.records = []org.Record{found}
	appendOrganizationEntry(t, cloud, forger, org.Entry{Kind: org.KindAddMember, Subject: org.Subject{UserID: "teammate", Role: org.RoleMember, RosterRoot: teammateRoot[:]}})
	if _, err := member.TrustHead(t.Context(), "org", organizationHead(cloud.records)); err == nil {
		t.Fatal("trusted an anchor signed by a key the served signer roster does not list")
	}
	if _, ok := store.snapshots["org"]; ok {
		t.Fatal("rejected trust stored a snapshot")
	}
}

// TestOrgRosterTrustHeadRefusesForgedResetOnAnyTeammate covers a fresh anchor
// signed by an untouched owner while bosso appends a reset to another admin's
// roster: with no earlier pin nothing marks that reset pending, so trusting
// would make the forged device an organization admin signing key.
func TestOrgRosterTrustHeadRefusesForgedResetOnAnyTeammate(t *testing.T) {
	member, cloud, store, ownerKey := memberSync(t)
	_, third, thirdWire := organizationSyncUser(t, "third", 43)
	thirdRoot := third.GenesisHash()
	cloud.members = append(cloud.members, thirdWire)
	appendOrganizationEntry(t, cloud, ownerKey, org.Entry{Kind: org.KindAddMember, Subject: org.Subject{UserID: "third", Role: org.RoleAdmin, RosterRoot: thirdRoot[:]}})
	forged := resetServedRoster(t, cloud, len(cloud.members)-1, ed25519.NewKeyFromSeed(bytes.Repeat([]byte{77}, 32)))
	if _, err := member.TrustHead(t.Context(), "org", organizationHead(cloud.records)); err == nil {
		t.Fatal("trusted an organization roster whose admin carries a reset no pin vouches for")
	}
	if _, ok := store.snapshots["org"]; ok {
		t.Fatal("rejected trust stored a snapshot")
	}
	if _, err := member.AdminSigningKey(t.Context(), "org", "third", forged); err == nil {
		t.Fatal("forged reset device became an admin signing key")
	}
}

func TestOrgRosterTrustHeadIgnoresUnboundOutsiderUnknownKind(t *testing.T) {
	member, cloud, _, _ := memberSync(t)
	outsiderKey, outsiderRoster, outsiderWire := organizationSyncUser(t, "outsider", 88)
	outsiderHead := outsiderRoster.Head()
	outsiderDevice := outsiderRoster.Devices()[0].ID
	var raw bytes.Buffer
	raw.WriteString(device.DomainEntry)
	writeField := func(b []byte) {
		_ = binary.Write(&raw, binary.BigEndian, uint32(len(b)))
		raw.Write(b)
	}
	var seqRaw, createdRaw [8]byte
	binary.BigEndian.PutUint64(seqRaw[:], 1)
	binary.BigEndian.PutUint64(createdRaw[:], 1700000100)
	for _, field := range [][]byte{
		{device.EntryVersion}, []byte("outsider"), seqRaw[:], outsiderHead.Hash[:],
		[]byte("future_kind"), []byte(outsiderDevice), nil, nil, nil, nil, nil, nil,
		createdRaw[:], []byte(outsiderDevice),
	} {
		writeField(field)
	}
	unknownEntry := raw.Bytes()
	unknownHash := device.EntryHash(unknownEntry)
	outsiderWire.Entries = append(outsiderWire.Entries, &pb.DeviceRosterEntry{
		Seq:       1,
		Entry:     unknownEntry,
		Signature: ed25519.Sign(outsiderKey, unknownEntry),
		EntryHash: unknownHash[:],
	})
	outsiderWire.Head = &pb.DeviceRosterHead{Seq: 1, EntryHash: unknownHash[:]}
	cloud.members = append(cloud.members, outsiderWire)

	if _, err := member.TrustHead(t.Context(), "org", organizationHead(cloud.records)); err != nil {
		t.Fatalf("TrustHead blocked by unbound outsider unknown entry kind: %v", err)
	}
}

func TestOrgRosterTrustHeadAndSyncRejectForgedTeammateResetUnknownKind(t *testing.T) {
	// 1. Fresh TrustHead with a server-appended reset + unknown device kind on a teammate
	//    must fail closed with ErrUnauthorizedSigner rather than spoofing ErrUnknownEntryKind.
	member, cloud, store, ownerKey := memberSync(t)
	_, third, thirdWire := organizationSyncUser(t, "third", 43)
	thirdRoot := third.GenesisHash()
	cloud.members = append(cloud.members, thirdWire)
	appendOrganizationEntry(t, cloud, ownerKey, org.Entry{
		Kind:    org.KindAddMember,
		Subject: org.Subject{UserID: "third", Role: org.RoleAdmin, RosterRoot: thirdRoot[:]},
	})
	attackerKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{78}, 32))
	attackerDev := resetServedRoster(t, cloud, len(cloud.members)-1, attackerKey)
	thirdMember := cloud.members[len(cloud.members)-1]
	unknownRec := makeUnknownDeviceEntry("third", thirdMember.Head.Seq+1, [32]byte(thirdMember.Head.EntryHash), "future_device_op", attackerDev, attackerKey)
	unknownHash := device.EntryHash(unknownRec.Entry)
	thirdMember.Entries = append(thirdMember.Entries, &pb.DeviceRosterEntry{
		Seq:       thirdMember.Head.Seq + 1,
		Entry:     unknownRec.Entry,
		Signature: unknownRec.Signature,
		EntryHash: unknownHash[:],
	})
	thirdMember.Head = &pb.DeviceRosterHead{Seq: thirdMember.Head.Seq + 1, EntryHash: unknownHash[:]}

	if _, err := member.TrustHead(t.Context(), "org", organizationHead(cloud.records)); !errors.Is(err, device.ErrUnauthorizedSigner) || errors.Is(err, device.ErrUnknownEntryKind) {
		t.Fatalf("TrustHead(forged reset + unknown device kind) err = %v, want ErrUnauthorizedSigner (not ErrUnknownEntryKind)", err)
	}
	if _, ok := store.snapshots["org"]; ok {
		t.Fatal("rejected TrustHead stored a snapshot")
	}

	// 2. After anchoring, a newly added unpinned teammate carrying a forged reset + unknown org entry kind
	//    must also fail closed without spoofing org.ErrUnknownEntryKind.
	member2, cloud2, _, ownerKey2 := memberSync(t)
	if _, err := member2.TrustHead(t.Context(), "org", organizationHead(cloud2.records)); err != nil {
		t.Fatalf("TrustHead initial: %v", err)
	}
	_, fourth, fourthWire := organizationSyncUser(t, "fourth", 44)
	fourthRoot := fourth.GenesisHash()
	cloud2.members = append(cloud2.members, fourthWire)
	appendOrganizationEntry(t, cloud2, ownerKey2, org.Entry{
		Kind:    org.KindAddMember,
		Subject: org.Subject{UserID: "fourth", Role: org.RoleAdmin, RosterRoot: fourthRoot[:]},
	})
	attackerKey2 := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{79}, 32))
	attackerDev2 := resetServedRoster(t, cloud2, len(cloud2.members)-1, attackerKey2)
	prevOrgHash := org.EntryHash(cloud2.records[len(cloud2.records)-1].Entry)
	cloud2.records = append(cloud2.records, makeUnknownOrgEntry("org", uint64(len(cloud2.records)), prevOrgHash, "future_org_op", "fourth", attackerDev2, attackerKey2))

	if err := member2.SyncOrganization(t.Context(), "org"); !errors.Is(err, device.ErrUntrustedReset) || errors.Is(err, org.ErrUnknownEntryKind) {
		t.Fatalf("SyncOrganization(forged reset + unknown org kind) err = %v, want ErrUntrustedReset (not org.ErrUnknownEntryKind)", err)
	}
}
