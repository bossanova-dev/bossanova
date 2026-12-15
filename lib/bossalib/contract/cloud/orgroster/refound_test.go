package orgroster

import (
	"errors"
	"testing"

	"github.com/recurser/bossalib/contract/cloud/deviceroster"
)

// resetTestUser appends a self-signed reset by a new device to base's
// roster and verifies it with the reset trusted.
func resetTestUser(t *testing.T, base testUser, seed byte) (testUser, testDevice) {
	t.Helper()
	dev := makeTestDevice(t, seed)
	prev := deviceroster.EntryHash(base.records[len(base.records)-1].Entry)
	rec, err := deviceroster.Sign(deviceroster.Entry{
		Version:    deviceroster.EntryVersion,
		UserScope:  base.userID,
		Seq:        uint64(len(base.records)),
		PrevHash:   prev[:],
		Kind:       deviceroster.KindReset,
		DeviceID:   dev.id,
		DeviceKind: deviceroster.DeviceKindDaemon,
		Label:      base.userID + "-reset",
		SigningPub: dev.pub,
		CreatedAt:  1700000009000,
		Signer:     dev.id,
	}, dev.priv)
	if err != nil {
		t.Fatalf("Sign reset for %s: %v", base.userID, err)
	}
	out := base
	out.records = append(append([]deviceroster.Record(nil), base.records...), rec)
	out.roster, err = deviceroster.Verify(base.userID, out.records, nil)
	if err != nil {
		t.Fatalf("Verify reset roster for %s: %v", base.userID, err)
	}
	return out, dev
}

type refoundFixture struct {
	alice, aliceReset testUser
	resetDev          testDevice
	found             Record
	foundHash         [32]byte
}

func newRefoundFixture(t *testing.T) refoundFixture {
	t.Helper()
	alice := makeTestUser(t, "user_alice", 0x11, 0x12, false)
	aliceReset, resetDev := resetTestUser(t, alice, 0x13)
	found, err := Sign(Entry{
		Version: EntryVersion, OrganizationID: "org_sole", Kind: KindFound,
		Subject:   Subject{UserID: alice.userID, Role: RoleAdmin, RosterRoot: alice.root[:]},
		CreatedAt: 1700100000000, SignerUserID: alice.userID, SignerDeviceID: alice.dev1.id,
	}, alice.dev1.priv)
	if err != nil {
		t.Fatalf("Sign found: %v", err)
	}
	return refoundFixture{alice: alice, aliceReset: aliceReset, resetDev: resetDev, found: found, foundHash: EntryHash(found.Entry)}
}

func (f refoundFixture) sign(t *testing.T, seq uint64, prev [32]byte, kind EntryKind, subject Subject, signer testUser, dev testDevice) Record {
	t.Helper()
	rec, err := Sign(Entry{
		Version: EntryVersion, OrganizationID: "org_sole", Seq: seq, PrevHash: prev[:], Kind: kind,
		Subject: subject, CreatedAt: 1700100009000, SignerUserID: signer.userID, SignerDeviceID: dev.id,
	}, dev.priv)
	if err != nil {
		t.Fatalf("Sign %s: %v", kind, err)
	}
	return rec
}

func (f refoundFixture) refound(t *testing.T, seq uint64, prev [32]byte, dev testDevice) Record {
	t.Helper()
	return f.sign(t, seq, prev, KindRefound, Subject{UserID: f.alice.userID, Role: RoleAdmin, RosterRoot: f.alice.root[:]}, f.alice, dev)
}

func TestRefoundStartsANewEpochForASoleOwnerAfterReset_DeviceRoster_AC303601(t *testing.T) {
	f := newRefoundFixture(t)
	rosters := makeRosterMap(f.aliceReset)
	records := []Record{f.found, f.refound(t, 1, f.foundHash, f.resetDev)}

	// Without the refound, the founding device the reset revoked breaks
	// every fresh verifier: the dead end the refound removes.
	if _, err := Verify("org_sole", records[:1], nil, rosters); !errors.Is(err, ErrSignerDeviceRevoked) {
		t.Fatalf("Verify(found only) err = %v, want ErrSignerDeviceRevoked", err)
	}

	roster, err := Verify("org_sole", records, nil, rosters)
	if err != nil {
		t.Fatalf("Verify(refound) err = %v", err)
	}
	if _, pending := roster.PendingRefound(); pending {
		t.Fatal("an unpinned verifier must not see the refound as pending")
	}
	if role, root, ok := roster.Role(f.alice.userID); !ok || role != RoleAdmin || root != f.alice.root {
		t.Fatalf("Role(alice) = (%s, %x, %v), want admin", role, root, ok)
	}

	// A further entry signed by the reset device verifies on top of the epoch.
	bob := makeTestUser(t, "user_bob", 0x21, 0, false)
	refoundHash := EntryHash(records[1].Entry)
	addBob := f.sign(t, 2, refoundHash, KindAddMember, Subject{UserID: bob.userID, Role: RoleMember, RosterRoot: bob.root[:]}, f.alice, f.resetDev)
	grown, err := Verify("org_sole", append(records, addBob), nil, makeRosterMap(f.aliceReset, bob))
	if err != nil || len(grown.Members()) != 2 {
		t.Fatalf("Verify(after refound) = (%v, %v), want two members", grown, err)
	}
}

func TestRefoundPastThePinIsPendingUntilItsOwnMemberTrustsIt_DeviceRoster_AC303601(t *testing.T) {
	f := newRefoundFixture(t)
	rosters := makeRosterMap(f.aliceReset)
	records := []Record{f.found, f.refound(t, 1, f.foundHash, f.resetDev)}
	pinned := &Head{Seq: 0, Hash: f.foundHash}

	roster, err := Verify("org_sole", records, pinned, rosters)
	if err != nil {
		t.Fatalf("Verify(pinned below refound) err = %v", err)
	}
	pending, ok := roster.PendingRefound()
	if !ok || pending.Seq != 1 || pending.UserID != f.alice.userID || pending.DeviceID != f.resetDev.id {
		t.Fatalf("PendingRefound = (%+v, %v), want seq 1 by alice's reset device", pending, ok)
	}
	if len(roster.Members()) != 0 {
		t.Fatalf("a pending epoch projects members %v, want none", roster.Members())
	}
	if err := roster.RequireTrusted(); !errors.Is(err, ErrUntrustedRefound) {
		t.Fatalf("RequireTrusted err = %v, want ErrUntrustedRefound", err)
	}

	// Another member's client never trusts it.
	if _, err := VerifyAsMember("org_sole", records, pinned, rosters, "user_bob"); !errors.Is(err, ErrUntrustedRefound) {
		t.Fatalf("VerifyAsMember(bob) err = %v, want ErrUntrustedRefound", err)
	}
	// The re-founding member's client trusts it, then pins past it.
	trusted, err := VerifyAsMember("org_sole", records, pinned, rosters, f.alice.userID)
	if err != nil {
		t.Fatalf("VerifyAsMember(alice) err = %v", err)
	}
	if _, still := trusted.PendingRefound(); still || trusted.Head() != pending.Head() {
		t.Fatalf("trusted roster head = %+v, want the refound head %+v", trusted.Head(), pending.Head())
	}
	if _, _, ok := trusted.Role(f.alice.userID); !ok {
		t.Fatal("trusted epoch must list alice")
	}

	// While alice's own reset is still pending on this client, the reset
	// device is not active, so the refound cannot verify at all.
	untrustedReset, err := deviceroster.Verify(f.alice.userID, f.aliceReset.records, &deviceroster.Head{Seq: 0, Hash: f.alice.root})
	if err != nil {
		t.Fatalf("Verify(alice, pinned below reset) err = %v", err)
	}
	pendingUser := f.aliceReset
	pendingUser.roster = untrustedReset
	if _, err := VerifyAsMember("org_sole", records, pinned, makeRosterMap(pendingUser), f.alice.userID); !errors.Is(err, ErrUnauthorizedSigner) {
		t.Fatalf("VerifyAsMember(untrusted reset) err = %v, want ErrUnauthorizedSigner", err)
	}
}

func TestRefoundIsRefusedForASharedOrganization_DeviceRoster_AC303601(t *testing.T) {
	f := newRefoundFixture(t)
	bob := makeTestUser(t, "user_bob", 0x21, 0, false)
	addBob := f.sign(t, 1, f.foundHash, KindAddMember, Subject{UserID: bob.userID, Role: RoleMember, RosterRoot: bob.root[:]}, f.alice, f.alice.dev1)
	records := []Record{f.found, addBob, f.refound(t, 2, EntryHash(addBob.Entry), f.resetDev)}

	_, err := Verify("org_sole", records, nil, makeRosterMap(f.aliceReset, bob))
	assertVerifyErr(t, err, ErrInvalidRefound, 2)
	_, err = Verify("org_sole", records, &Head{Seq: 1, Hash: EntryHash(addBob.Entry)}, makeRosterMap(f.aliceReset, bob))
	assertVerifyErr(t, err, ErrInvalidRefound, 2)
}

func TestRefoundNeedsADeviceFromATrustedReset_DeviceRoster_AC303601(t *testing.T) {
	f := newRefoundFixture(t)
	cases := map[string]struct {
		dev     testDevice
		rosters UserRosters
		want    error
	}{
		"no reset at all":          {dev: f.alice.dev1, rosters: makeRosterMap(f.alice), want: ErrInvalidRefound},
		"device the reset revoked": {dev: f.alice.dev2, rosters: makeRosterMap(f.aliceReset), want: ErrSignerDeviceRevoked},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Verify("org_sole", []Record{f.found, f.refound(t, 1, f.foundHash, tc.dev)}, nil, tc.rosters)
			assertVerifyErr(t, err, tc.want, 1)
		})
	}

	bad := f.sign(t, 1, f.foundHash, KindRefound, Subject{UserID: f.alice.userID, Role: RoleMember, RosterRoot: f.alice.root[:]}, f.alice, f.resetDev)
	_, err := Verify("org_sole", []Record{f.found, bad}, nil, makeRosterMap(f.aliceReset))
	assertVerifyErr(t, err, ErrInvalidRefound, 1)
	if _, err := Encode(Entry{OrganizationID: "org_sole", Kind: KindRefound, Subject: Subject{UserID: "u", Role: RoleAdmin, RosterRoot: f.alice.root[:]}, SignerUserID: "u", SignerDeviceID: "d"}); !errors.Is(err, ErrInvalidEntry) {
		t.Fatalf("Encode(refound at seq 0) err = %v, want ErrInvalidEntry", err)
	}
}

func TestReplayProjectsMembershipWithoutSignatures_DeviceRoster_AC303601(t *testing.T) {
	f := newRefoundFixture(t)
	roster, err := Replay("org_sole", []Record{f.found})
	if err != nil {
		t.Fatalf("Replay err = %v", err)
	}
	if members := roster.Members(); len(members) != 1 || members[0].UserID != f.alice.userID || roster.Head().Hash != f.foundHash {
		t.Fatalf("Replay members = %v head = %+v", members, roster.Head())
	}
	broken := Record{Entry: f.found.Entry, Signature: make([]byte, 64)}
	if _, err := Replay("org_sole", []Record{broken}); err != nil {
		t.Fatalf("Replay must not check signatures, err = %v", err)
	}
	if _, err := Replay("org_other", []Record{f.found}); !errors.Is(err, ErrWrongOrganization) {
		t.Fatalf("Replay(wrong org) err = %v", err)
	}
}

func TestVerifyAsMemberRejectsUntrustedRefoundBeforeMemberRosterLookup(t *testing.T) {
	f := newRefoundFixture(t)
	mallory := makeTestUser(t, "user_mallory", 0x91, 0, false)
	malloryReset, malloryResetDev := resetTestUser(t, mallory, 0x92)

	addMalloryRaw, err := Encode(Entry{
		OrganizationID: "org_sole",
		Seq:            1,
		PrevHash:       f.foundHash[:],
		Kind:           KindAddMember,
		Subject:        Subject{UserID: mallory.userID, Role: RoleAdmin, RosterRoot: malloryReset.root[:]},
		CreatedAt:      1700100001000,
		SignerUserID:   f.alice.userID,
		SignerDeviceID: f.alice.dev1.id,
	})
	if err != nil {
		t.Fatalf("Encode addMallory: %v", err)
	}
	addMallory := Record{Entry: addMalloryRaw, Signature: make([]byte, 64)}
	addMalloryHash := EntryHash(addMallory.Entry)

	removeAliceRaw, err := Encode(Entry{
		OrganizationID: "org_sole",
		Seq:            2,
		PrevHash:       addMalloryHash[:],
		Kind:           KindRemoveMember,
		Subject:        Subject{UserID: f.alice.userID},
		CreatedAt:      1700100002000,
		SignerUserID:   mallory.userID,
		SignerDeviceID: mallory.dev1.id,
	})
	if err != nil {
		t.Fatalf("Encode removeAlice: %v", err)
	}
	removeAlice := Record{Entry: removeAliceRaw, Signature: make([]byte, 64)}
	removeAliceHash := EntryHash(removeAlice.Entry)

	refoundMallory, err := Sign(Entry{
		OrganizationID: "org_sole",
		Seq:            3,
		PrevHash:       removeAliceHash[:],
		Kind:           KindRefound,
		Subject:        Subject{UserID: mallory.userID, Role: RoleAdmin, RosterRoot: malloryReset.root[:]},
		CreatedAt:      1700100003000,
		SignerUserID:   mallory.userID,
		SignerDeviceID: malloryResetDev.id,
	}, malloryResetDev.priv)
	if err != nil {
		t.Fatalf("Sign refoundMallory: %v", err)
	}

	records := []Record{f.found, addMallory, removeAlice, refoundMallory}
	pinned := &Head{Seq: 0, Hash: f.foundHash}

	var lookups []string
	rosters := UserRostersFunc(func(userID string, root [32]byte) (*deviceroster.Roster, error) {
		lookups = append(lookups, userID)
		if userID == mallory.userID {
			return nil, deviceroster.ErrUnknownEntryKind
		}
		return f.aliceReset.roster, nil
	})

	for _, memberUserID := range []string{f.alice.userID, ""} {
		lookups = nil
		_, err := VerifyAsMember("org_sole", records, pinned, rosters, memberUserID)
		assertVerifyErr(t, err, ErrUntrustedRefound, 3)
		if errors.Is(err, deviceroster.ErrUnknownEntryKind) {
			t.Fatalf("VerifyAsMember(%q) leaked deviceroster.ErrUnknownEntryKind: %v", memberUserID, err)
		}
		if len(lookups) != 0 {
			t.Fatalf("VerifyAsMember(%q) looked up rosters %v, want none before rejecting untrusted refound", memberUserID, lookups)
		}
	}
}
