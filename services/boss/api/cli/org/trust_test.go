package org

import (
	"bytes"
	"crypto/ed25519"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func commandMemberRoster(t *testing.T, user string, seed byte) (*pb.OrganizationMemberRoster, ed25519.PrivateKey, string) {
	t.Helper()
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, 32))
	pub := key.Public().(ed25519.PublicKey)
	id, err := device.DeviceID(pub)
	if err != nil {
		t.Fatal(err)
	}
	record, err := device.Sign(device.Entry{UserScope: user, Kind: device.KindGenesis, DeviceID: id, DeviceKind: device.DeviceKindDaemon, SigningPub: pub, Signer: id}, key)
	if err != nil {
		t.Fatal(err)
	}
	hash := device.EntryHash(record.Entry)
	return &pb.OrganizationMemberRoster{UserId: user, Head: &pb.DeviceRosterHead{EntryHash: hash[:]}, Entries: []*pb.DeviceRosterEntry{{Entry: record.Entry, Signature: record.Signature, EntryHash: hash[:]}}}, key, id
}

func commandMemberFingerprint(t *testing.T, member *pb.OrganizationMemberRoster) string {
	t.Helper()
	genesis, err := device.Decode(member.Entries[0].Entry)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint, err := device.Fingerprint(genesis.SigningPub, genesis.SealingPub)
	if err != nil {
		t.Fatal(err)
	}
	return fingerprint
}

func TestOrgRosterRejectsAvailableNonsignerRootSubstitution_Organizations_AC286403(t *testing.T) {
	r := newRosterCommandRelay(t)
	if _, err := runRoster(t, r, "found"); err != nil {
		t.Fatal(err)
	}
	if _, err := runRoster(t, r, "add", "member", "--fingerprint", commandMemberFingerprint(t, r.users[1])); err != nil {
		t.Fatal(err)
	}
	r.pins = make(map[string][][]byte)
	r.users[1], _, _ = commandMemberRoster(t, "member", 3)
	before := r.signCalls
	for _, args := range [][]string{{"list"}, {"remove", "member"}} {
		if _, err := runRoster(t, r, args...); err == nil {
			t.Fatalf("substituted nonsigner root accepted by %v", args)
		}
	}
	if r.signCalls != before || len(r.pins) != 0 {
		t.Fatal("substituted member roster reached signing or local pinning")
	}
}

func adminCommandRelay(t *testing.T, promote bool) *rosterCommandRelay {
	t.Helper()
	r := newRosterCommandRelay(t)
	if _, err := runRoster(t, r, "found"); err != nil {
		t.Fatal(err)
	}
	role := "admin"
	if promote {
		role = "member"
	}
	if _, err := runRoster(t, r, "add", "member", "--fingerprint", commandMemberFingerprint(t, r.users[1]), "--role", role); err != nil {
		t.Fatal(err)
	}
	if promote {
		if _, err := runRoster(t, r, "role", "member", "admin"); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func useMemberDaemon(t *testing.T, r *rosterCommandRelay) {
	t.Helper()
	r.ownerUser = "member"
	r.key = ed25519.NewKeyFromSeed(bytes.Repeat([]byte{2}, 32))
	entry, err := device.Decode(r.users[1].Entries[0].Entry)
	if err != nil {
		t.Fatal(err)
	}
	r.ownID = entry.DeviceID
	r.local = &pb.ListRosterDevicesResponse{OwnDeviceId: r.ownID, HeadSeq: r.users[1].Head.Seq, HeadHash: r.users[1].Head.EntryHash}
	r.pins = make(map[string][][]byte)
}

func TestOrgRosterTrustBootstrap_Organizations_AC286402(t *testing.T) {
	for _, promote := range []bool{false, true} {
		t.Run(map[bool]string{false: "added", true: "promoted"}[promote], func(t *testing.T) {
			r := adminCommandRelay(t, promote)
			head := orgroster.EntryHash(r.entries[len(r.entries)-1].Entry)
			trusted := hex.EncodeToString(head[:])
			out, err := runRoster(t, r, "list")
			if err != nil || !strings.Contains(out, trusted) {
				t.Fatalf("existing admin could not share trusted head: %q %v", out, err)
			}
			useMemberDaemon(t, r)
			if _, err = runRoster(t, r, "list"); err == nil {
				t.Fatal("new admin trusted cloud chain without bootstrap")
			}
			before := r.signCalls
			for _, bad := range []string{"", "abcd", strings.Repeat("0", 64)} {
				if _, err = runRoster(t, r, "trust", "--head", bad); err == nil || len(r.pins) != 0 {
					t.Fatalf("bad trusted head accepted: %q %v", bad, err)
				}
			}
			if _, err = runRoster(t, r, "trust", "--head", trusted); err != nil {
				t.Fatal(err)
			}
			if len(r.pins) != 1 || r.signCalls != before {
				t.Fatal("bootstrap did not pin locally or unexpectedly signed")
			}
			if len(r.daemonTrust) != 1 || r.daemonTrust[0] != head {
				t.Fatalf("daemon anchors %x, want the trusted head", r.daemonTrust)
			}
			if _, err = runRoster(t, r, "list"); err != nil {
				t.Fatal(err)
			}
			if _, err = runRoster(t, r, "role", "owner", "member"); err != nil {
				t.Fatalf("new admin's first write failed: %v", err)
			}
			r.entries = r.entries[:len(r.entries)-1]
			if _, err = runRoster(t, r, "trust", "--head", trusted); !errors.Is(err, orgroster.ErrRollback) {
				t.Fatalf("explicit bootstrap bypassed an existing newer pin: %v", err)
			}
		})
	}
}

func TestOrgRosterBootstrapRejectsInactiveLocalOwner(t *testing.T) {
	r := adminCommandRelay(t, false)
	if _, err := runRoster(t, r, "remove", "member"); err != nil {
		t.Fatal(err)
	}
	head := orgroster.EntryHash(r.entries[len(r.entries)-1].Entry)
	useMemberDaemon(t, r)
	before := r.signCalls
	if _, err := runRoster(t, r, "trust", "--head", hex.EncodeToString(head[:])); err == nil {
		t.Fatal("departed local owner established organization trust")
	}
	if len(r.pins) != 0 || r.signCalls != before {
		t.Fatal("inactive owner reached signing or local pinning")
	}
}

func TestOrgRosterBootstrapRejectsSubstitutedOrganization(t *testing.T) {
	r := adminCommandRelay(t, false)
	head := orgroster.EntryHash(r.entries[len(r.entries)-1].Entry)
	useMemberDaemon(t, r)
	rogue, key, id := commandMemberRoster(t, "rogue", 3)
	r.users = append(r.users, rogue)
	rogueRoot := device.EntryHash(rogue.Entries[0].Entry)
	memberRoot := device.EntryHash(r.users[1].Entries[0].Entry)
	found, err := orgroster.Sign(orgroster.Entry{OrganizationID: "org", Kind: orgroster.KindFound, SignerUserID: "rogue", SignerDeviceID: id, Subject: orgroster.Subject{UserID: "rogue", Role: orgroster.RoleAdmin, RosterRoot: rogueRoot[:]}}, key)
	if err != nil {
		t.Fatal(err)
	}
	previous := orgroster.EntryHash(found.Entry)
	add, err := orgroster.Sign(orgroster.Entry{OrganizationID: "org", Seq: 1, PrevHash: previous[:], Kind: orgroster.KindAddMember, SignerUserID: "rogue", SignerDeviceID: id, Subject: orgroster.Subject{UserID: "member", Role: orgroster.RoleAdmin, RosterRoot: memberRoot[:]}}, key)
	if err != nil {
		t.Fatal(err)
	}
	r.entries = []orgroster.Record{found, add}
	before := r.signCalls
	if _, err = runRoster(t, r, "trust", "--head", hex.EncodeToString(head[:])); err == nil {
		t.Fatal("cloud substituted organization accepted during bootstrap")
	}
	if r.signCalls != before || len(r.pins) != 0 {
		t.Fatal("substituted organization reached signing or local pinning")
	}
}

func TestOrgRosterBootstrapAfterHistoricalSignerRevocation(t *testing.T) {
	r := adminCommandRelay(t, false)
	oldKey, oldID := r.key, r.ownID
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, 32))
	pub := key.Public().(ed25519.PublicKey)
	id, err := device.DeviceID(pub)
	if err != nil {
		t.Fatal(err)
	}
	appendDeviceRecord(t, r, device.Entry{Kind: device.KindAdd, DeviceID: id, DeviceKind: device.DeviceKindDaemon, SigningPub: pub}, oldKey, oldID)
	appendDeviceRecord(t, r, device.Entry{Kind: device.KindRevoke, DeviceID: oldID}, key, id)
	r.key, r.ownID = key, id
	r.local = &pb.ListRosterDevicesResponse{OwnDeviceId: id, HeadSeq: r.users[0].Head.Seq, HeadHash: r.users[0].Head.EntryHash}
	if _, err = runRoster(t, r, "list"); err != nil {
		t.Fatal(err)
	}
	head := orgroster.EntryHash(r.entries[len(r.entries)-1].Entry)
	useMemberDaemon(t, r)
	if _, err = runRoster(t, r, "trust", "--head", hex.EncodeToString(head[:])); err != nil {
		t.Fatalf("authenticated historical head rejected: %v", err)
	}
	if _, err = runRoster(t, r, "role", "owner", "member"); err != nil {
		t.Fatalf("bootstrapped admin cannot extend chain: %v", err)
	}
	pinned := append([]orgroster.Record(nil), r.entries...)
	r.entries = r.entries[:1]
	if _, err = runRoster(t, r, "trust", "--head", hex.EncodeToString(head[:])); !errors.Is(err, orgroster.ErrRollback) {
		t.Fatalf("bootstrap bypassed newer local pin: %v", err)
	}
	r.entries = pinned
	entry, err := orgroster.Decode(r.entries[2].Entry)
	if err != nil {
		t.Fatal(err)
	}
	entry.Subject.Role = orgroster.RoleAdmin
	r.entries[2], err = orgroster.Sign(entry, r.key)
	if err != nil {
		t.Fatal(err)
	}
	fork := orgroster.EntryHash(r.entries[2].Entry)
	if _, err = runRoster(t, r, "trust", "--head", hex.EncodeToString(fork[:])); !errors.Is(err, orgroster.ErrFork) {
		t.Fatalf("bootstrap replaced existing local pin with fork: %v", err)
	}
}

func TestOrgRosterTrustPinsOnlyAHeadTheDaemonAccepted(t *testing.T) {
	r := adminCommandRelay(t, false)
	head := orgroster.EntryHash(r.entries[len(r.entries)-1].Entry)
	useMemberDaemon(t, r)
	r.daemonTrustErr = errors.New("trusted organization roster head is not signed by an active device of its signer")
	if _, err := runRoster(t, r, "trust", "--head", hex.EncodeToString(head[:])); err == nil {
		t.Fatal("trust succeeded while the daemon refused the head")
	}
	if len(r.pins) != 0 {
		t.Fatal("pinned a head the daemon refused")
	}
	r.daemonTrustErr = nil
	if _, err := runRoster(t, r, "trust", "--head", hex.EncodeToString(head[:])); err != nil {
		t.Fatal(err)
	}
	if len(r.pins) != 1 || len(r.daemonTrust) != 1 {
		t.Fatalf("pins %d daemon anchors %d, want one each", len(r.pins), len(r.daemonTrust))
	}
}

func TestOrgRosterTrustAcceptsAnEarlierAnchorOfTheVerifiedChain(t *testing.T) {
	r := adminCommandRelay(t, true)
	anchor := orgroster.EntryHash(r.entries[1].Entry)
	head := orgroster.EntryHash(r.entries[len(r.entries)-1].Entry)
	if anchor == head {
		t.Fatal("fixture anchor must precede the roster head")
	}
	useMemberDaemon(t, r)
	unknown := orgroster.EntryHash([]byte("not an entry of this roster"))
	if _, err := runRoster(t, r, "trust", "--head", hex.EncodeToString(unknown[:])); err == nil {
		t.Fatal("trusted a hash that is not an entry of the verified chain")
	}
	if len(r.pins) != 0 || len(r.daemonTrust) != 0 {
		t.Fatal("unknown hash reached the daemon or local pinning")
	}
	if _, err := runRoster(t, r, "trust", "--head", hex.EncodeToString(anchor[:])); err != nil {
		t.Fatalf("earlier anchor of the verified chain rejected: %v", err)
	}
	if len(r.daemonTrust) != 1 || r.daemonTrust[0] != anchor {
		t.Fatalf("daemon anchors %x, want the earlier anchor", r.daemonTrust)
	}
	if len(r.pins) != 1 {
		t.Fatalf("pins %d, want one", len(r.pins))
	}
	if _, err := runRoster(t, r, "list"); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyMemberDefersUnknownEntryKindToVerify(t *testing.T) {
	member, key, ownID := commandMemberRoster(t, "alice", 21)
	genesisHash := member.Head.EntryHash
	var seqBuf, createdBuf [8]byte
	binary.BigEndian.PutUint64(seqBuf[:], 1)
	binary.BigEndian.PutUint64(createdBuf[:], 1700000010)

	raw := append([]byte(nil), device.DomainEntry...)
	for _, f := range [][]byte{
		{device.EntryVersion}, []byte("alice"), seqBuf[:], genesisHash,
		[]byte("future_kind"), []byte(ownID), nil, nil, nil, nil, nil, nil,
		createdBuf[:], []byte(ownID),
	} {
		raw = binary.BigEndian.AppendUint32(raw, uint32(len(f)))
		raw = append(raw, f...)
	}
	hash := device.EntryHash(raw)

	forged := &pb.OrganizationMemberRoster{
		UserId: "alice",
		Head:   &pb.DeviceRosterHead{Seq: 1, EntryHash: hash[:]},
		Entries: []*pb.DeviceRosterEntry{
			member.Entries[0],
			{Seq: 1, Entry: raw, Signature: make([]byte, ed25519.SignatureSize), EntryHash: hash[:]},
		},
	}
	if _, _, err := verifyMember(forged, nil); !errors.Is(err, device.ErrBadSignature) || errors.Is(err, device.ErrUnknownEntryKind) {
		t.Fatalf("verifyMember(forged unknown kind) err = %v, want ErrBadSignature (not ErrUnknownEntryKind)", err)
	}

	signed := &pb.OrganizationMemberRoster{
		UserId: "alice",
		Head:   &pb.DeviceRosterHead{Seq: 1, EntryHash: hash[:]},
		Entries: []*pb.DeviceRosterEntry{
			member.Entries[0],
			{Seq: 1, Entry: raw, Signature: ed25519.Sign(key, raw), EntryHash: hash[:]},
		},
	}
	if _, _, err := verifyMember(signed, nil); !errors.Is(err, device.ErrUnknownEntryKind) {
		t.Fatalf("verifyMember(signed unknown kind) err = %v, want ErrUnknownEntryKind", err)
	}
}

func memberRosterWithUnknownEntryKind(t *testing.T, user string, seed byte) *pb.OrganizationMemberRoster {
	t.Helper()
	member, key, ownID := commandMemberRoster(t, user, seed)
	var seqBuf, createdBuf [8]byte
	binary.BigEndian.PutUint64(seqBuf[:], 1)
	binary.BigEndian.PutUint64(createdBuf[:], 1700000010)
	raw := append([]byte(nil), device.DomainEntry...)
	for _, f := range [][]byte{
		{device.EntryVersion}, []byte(user), seqBuf[:], member.Head.EntryHash,
		[]byte("future_kind"), []byte(ownID), nil, nil, nil, nil, nil, nil,
		createdBuf[:], []byte(ownID),
	} {
		raw = binary.BigEndian.AppendUint32(raw, uint32(len(f)))
		raw = append(raw, f...)
	}
	hash := device.EntryHash(raw)
	return &pb.OrganizationMemberRoster{
		UserId: user,
		Head:   &pb.DeviceRosterHead{Seq: 1, EntryHash: hash[:]},
		Entries: []*pb.DeviceRosterEntry{
			member.Entries[0],
			{Seq: 1, Entry: raw, Signature: ed25519.Sign(key, raw), EntryHash: hash[:]},
		},
	}
}

func TestOrgRosterIgnoresUnboundAndRejectsSubstitutedUnknownEntryKind(t *testing.T) {
	r := newRosterCommandRelay(t)
	memberFP := commandMemberFingerprint(t, r.users[1])
	outsider := memberRosterWithUnknownEntryKind(t, "outsider", 44)
	r.users = append(r.users, outsider)

	// 1. An unbound non-member carrying a signed unknown entry kind must not block CLI commands.
	if _, err := runRoster(t, r, "found"); err != nil {
		t.Fatalf("found blocked by unbound outsider unknown kind: %v", err)
	}
	if _, err := runRoster(t, r, "list"); err != nil {
		t.Fatalf("list blocked by unbound outsider unknown kind: %v", err)
	}

	// 2. Substituting the add target with a mismatched-fingerprint roster carrying an unknown kind
	//    must fail the --fingerprint check rather than leaking device.ErrUnknownEntryKind.
	realMember := r.users[1]
	r.users[1] = memberRosterWithUnknownEntryKind(t, "member", 45)
	if _, err := runRoster(t, r, "add", "member", "--fingerprint", memberFP); err == nil || errors.Is(err, device.ErrUnknownEntryKind) {
		t.Fatalf("add with substituted unknown-kind roster err = %v, want fingerprint mismatch without ErrUnknownEntryKind", err)
	}

	// 2b. Placing an unknown non-empty kind in Entries[0] must also fail the --fingerprint check
	//     rather than leaking device.ErrUnknownEntryKind before fingerprint/signature verification.
	var seq0Buf, created0Buf [8]byte
	binary.BigEndian.PutUint64(created0Buf[:], 1700000010)
	rawSeq0 := append([]byte(nil), device.DomainEntry...)
	for _, f := range [][]byte{
		{device.EntryVersion}, []byte("member"), seq0Buf[:], nil,
		[]byte("future_genesis_kind"), []byte("dev_fake"), nil, nil, nil, nil, nil, nil,
		created0Buf[:], []byte("dev_fake"),
	} {
		rawSeq0 = binary.BigEndian.AppendUint32(rawSeq0, uint32(len(f)))
		rawSeq0 = append(rawSeq0, f...)
	}
	seq0Hash := device.EntryHash(rawSeq0)
	r.users[1] = &pb.OrganizationMemberRoster{
		UserId: "member",
		Head:   &pb.DeviceRosterHead{Seq: 0, EntryHash: seq0Hash[:]},
		Entries: []*pb.DeviceRosterEntry{
			{Seq: 0, Entry: rawSeq0, Signature: make([]byte, ed25519.SignatureSize), EntryHash: seq0Hash[:]},
		},
	}
	if _, err := runRoster(t, r, "add", "member", "--fingerprint", memberFP); err == nil || errors.Is(err, device.ErrUnknownEntryKind) {
		t.Fatalf("add with unknown-kind Entries[0] err = %v, want fingerprint mismatch without ErrUnknownEntryKind", err)
	}

	// 3. Adding the real member succeeds despite the unbound outsider, then substituting the active
	//    member's roster with a mismatched genesis + unknown kind fails root binding without ErrUnknownEntryKind.
	r.users[1] = realMember
	if _, err := runRoster(t, r, "add", "member", "--fingerprint", memberFP); err != nil {
		t.Fatalf("add blocked by unbound outsider unknown kind: %v", err)
	}
	if _, err := runRoster(t, r, "role", "member", "admin"); err != nil {
		t.Fatalf("role blocked by unbound outsider unknown kind: %v", err)
	}
	head := orgroster.EntryHash(r.entries[len(r.entries)-1].Entry)
	r.users[1] = memberRosterWithUnknownEntryKind(t, "member", 46)
	for _, args := range [][]string{{"list"}, {"remove", "member"}} {
		if _, err := runRoster(t, r, args...); err == nil || errors.Is(err, device.ErrUnknownEntryKind) {
			t.Fatalf("%v with substituted member unknown-kind roster err = %v, want non-upgrade error", args, err)
		}
	}

	// 4. Trust bootstrap also succeeds with an unbound outsider carrying an unknown entry kind.
	r.users[1] = realMember
	useMemberDaemon(t, r)
	if _, err := runRoster(t, r, "trust", "--head", hex.EncodeToString(head[:])); err != nil {
		t.Fatalf("trust blocked by unbound outsider unknown kind: %v", err)
	}
}

func appendSelfSignedReset(t *testing.T, base *pb.OrganizationMemberRoster, seed byte) (*pb.OrganizationMemberRoster, ed25519.PrivateKey, string) {
	t.Helper()
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, 32))
	pub := key.Public().(ed25519.PublicKey)
	devID, err := device.DeviceID(pub)
	if err != nil {
		t.Fatal(err)
	}
	seq := base.Head.Seq + 1
	rec, err := device.Sign(device.Entry{
		UserScope:  base.UserId,
		Seq:        seq,
		PrevHash:   base.Head.EntryHash,
		Kind:       device.KindReset,
		DeviceID:   devID,
		DeviceKind: device.DeviceKindDaemon,
		SigningPub: pub,
		CreatedAt:  1700000020,
		Signer:     devID,
	}, key)
	if err != nil {
		t.Fatal(err)
	}
	hash := device.EntryHash(rec.Entry)
	entries := append([]*pb.DeviceRosterEntry(nil), base.Entries...)
	entries = append(entries, &pb.DeviceRosterEntry{Seq: seq, Entry: rec.Entry, Signature: rec.Signature, EntryHash: hash[:]})
	return &pb.OrganizationMemberRoster{
		UserId:  base.UserId,
		Head:    &pb.DeviceRosterHead{Seq: seq, EntryHash: hash[:]},
		Entries: entries,
	}, key, devID
}

func appendUnknownDeviceEntry(base *pb.OrganizationMemberRoster, signerKey ed25519.PrivateKey, signerDev string) *pb.OrganizationMemberRoster {
	seq := base.Head.Seq + 1
	var seqBuf, createdBuf [8]byte
	binary.BigEndian.PutUint64(seqBuf[:], seq)
	binary.BigEndian.PutUint64(createdBuf[:], 1700000030)
	raw := append([]byte(nil), device.DomainEntry...)
	for _, f := range [][]byte{
		{device.EntryVersion}, []byte(base.UserId), seqBuf[:], base.Head.EntryHash,
		[]byte("future_device_op"), []byte(signerDev), nil, nil, nil, nil, nil, nil,
		createdBuf[:], []byte(signerDev),
	} {
		raw = binary.BigEndian.AppendUint32(raw, uint32(len(f)))
		raw = append(raw, f...)
	}
	hash := device.EntryHash(raw)
	entries := append([]*pb.DeviceRosterEntry(nil), base.Entries...)
	entries = append(entries, &pb.DeviceRosterEntry{
		Seq: seq, Entry: raw, Signature: ed25519.Sign(signerKey, raw), EntryHash: hash[:],
	})
	return &pb.OrganizationMemberRoster{
		UserId:  base.UserId,
		Head:    &pb.DeviceRosterHead{Seq: seq, EntryHash: hash[:]},
		Entries: entries,
	}
}

func TestOrgRosterRejectsForgedResetUnknownKindForUnpinnedMember(t *testing.T) {
	r := newRosterCommandRelay(t)
	if _, err := runRoster(t, r, "found"); err != nil {
		t.Fatal(err)
	}
	memberFP := commandMemberFingerprint(t, r.users[1])
	realMember := r.users[1]
	resetMember, attackerKey, attackerDev := appendSelfSignedReset(t, realMember, 81)
	resetWithUnknown := appendUnknownDeviceEntry(resetMember, attackerKey, attackerDev)

	// 1. Adding a member whose genuine genesis is followed by a forged reset + unknown device kind
	//    must fail closed with ErrUnauthorizedSigner rather than spoofing ErrUnknownEntryKind.
	r.users[1] = resetWithUnknown
	if _, err := runRoster(t, r, "add", "member", "--fingerprint", memberFP); !errors.Is(err, device.ErrUnauthorizedSigner) || errors.Is(err, device.ErrUnknownEntryKind) {
		t.Fatalf("add(forged reset + unknown device kind) err = %v, want ErrUnauthorizedSigner (not ErrUnknownEntryKind)", err)
	}

	// 2. Adding a member with a legitimate known-kind reset still works.
	r.users[1] = resetMember
	if _, err := runRoster(t, r, "add", "member", "--fingerprint", memberFP, "--role", "admin"); err != nil {
		t.Fatalf("add(known-kind reset member) err = %v, want nil", err)
	}

	// 3. Loading with no saved member pin rejects forged reset + unknown device kind without ErrUnknownEntryKind.
	r.pins = make(map[string][][]byte)
	r.users[1] = resetWithUnknown
	if _, err := runRoster(t, r, "list"); !errors.Is(err, device.ErrUnauthorizedSigner) || errors.Is(err, device.ErrUnknownEntryKind) {
		t.Fatalf("list(forged reset + unknown device kind) err = %v, want ErrUnauthorizedSigner (not ErrUnknownEntryKind)", err)
	}

	// 4. Loading with no saved member pin also rejects forged reset + unknown org entry kind without ErrUnknownEntryKind.
	r.users[1] = resetMember
	prevOrgHash := orgroster.EntryHash(r.entries[len(r.entries)-1].Entry)
	var seqBuf, createdBuf [8]byte
	binary.BigEndian.PutUint64(seqBuf[:], uint64(len(r.entries)))
	binary.BigEndian.PutUint64(createdBuf[:], 1700000040)
	orgRaw := append([]byte(nil), orgroster.DomainEntry...)
	for _, f := range [][]byte{
		{orgroster.EntryVersion}, []byte("org"), seqBuf[:], prevOrgHash[:],
		[]byte("future_org_op"), []byte("member"), nil, nil,
		createdBuf[:], []byte("member"), []byte(attackerDev),
	} {
		orgRaw = binary.BigEndian.AppendUint32(orgRaw, uint32(len(f)))
		orgRaw = append(orgRaw, f...)
	}
	r.entries = append(r.entries, orgroster.Record{Entry: orgRaw, Signature: ed25519.Sign(attackerKey, orgRaw)})
	if _, err := runRoster(t, r, "list"); !errors.Is(err, orgroster.ErrUnauthorizedSigner) || errors.Is(err, orgroster.ErrUnknownEntryKind) {
		t.Fatalf("list(forged reset + unknown org kind) err = %v, want orgroster.ErrUnauthorizedSigner (not orgroster.ErrUnknownEntryKind)", err)
	}
}
