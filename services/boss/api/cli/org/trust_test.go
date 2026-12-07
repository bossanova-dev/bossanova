package org

import (
	"bytes"
	"crypto/ed25519"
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
