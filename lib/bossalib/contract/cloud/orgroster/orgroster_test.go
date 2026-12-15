package orgroster

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/recurser/bossalib/contract/cloud/deviceroster"
)

type testDevice struct {
	seed []byte
	priv ed25519.PrivateKey
	pub  ed25519.PublicKey
	id   string
}

type testUser struct {
	userID  string
	dev1    testDevice
	dev2    testDevice
	root    [32]byte
	records []deviceroster.Record
	roster  *deviceroster.Roster
}

type rosterKey struct {
	userID string
	root   [32]byte
}

func makeTestDevice(t *testing.T, fill byte) testDevice {
	t.Helper()
	seed := bytes.Repeat([]byte{fill}, ed25519.SeedSize)
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	id, err := deviceroster.DeviceID(pub)
	if err != nil {
		t.Fatalf("DeviceID: %v", err)
	}
	return testDevice{seed: seed, priv: priv, pub: pub, id: id}
}

func makeTestUser(t *testing.T, userID string, seed1, seed2 byte, revokeDev1 bool) testUser {
	t.Helper()
	d1 := makeTestDevice(t, seed1)
	genRec, err := deviceroster.Sign(deviceroster.Entry{
		Version:    deviceroster.EntryVersion,
		UserScope:  userID,
		Seq:        0,
		Kind:       deviceroster.KindGenesis,
		DeviceID:   d1.id,
		DeviceKind: deviceroster.DeviceKindDaemon,
		Label:      userID + "-dev1",
		SigningPub: d1.pub,
		CreatedAt:  1700000000000,
		Signer:     d1.id,
	}, d1.priv)
	if err != nil {
		t.Fatalf("Sign genesis for %s: %v", userID, err)
	}
	root := deviceroster.EntryHash(genRec.Entry)
	recs := []deviceroster.Record{genRec}
	prevHash := root

	var d2 testDevice
	if seed2 != 0 {
		d2 = makeTestDevice(t, seed2)
		addRec, err := deviceroster.Sign(deviceroster.Entry{
			Version:    deviceroster.EntryVersion,
			UserScope:  userID,
			Seq:        1,
			PrevHash:   prevHash[:],
			Kind:       deviceroster.KindAdd,
			DeviceID:   d2.id,
			DeviceKind: deviceroster.DeviceKindCLI,
			Label:      userID + "-dev2",
			SigningPub: d2.pub,
			CreatedAt:  1700000001000,
			Signer:     d1.id,
		}, d1.priv)
		if err != nil {
			t.Fatalf("Sign add dev2 for %s: %v", userID, err)
		}
		recs = append(recs, addRec)
		prevHash = deviceroster.EntryHash(addRec.Entry)
	}

	if revokeDev1 {
		revRec, err := deviceroster.Sign(deviceroster.Entry{
			Version:   deviceroster.EntryVersion,
			UserScope: userID,
			Seq:       uint64(len(recs)),
			PrevHash:  prevHash[:],
			Kind:      deviceroster.KindRevoke,
			DeviceID:  d1.id,
			CreatedAt: 1700000002000,
			Signer:    d2.id,
		}, d2.priv)
		if err != nil {
			t.Fatalf("Sign revoke dev1 for %s: %v", userID, err)
		}
		recs = append(recs, revRec)
	}

	dr, err := deviceroster.Verify(userID, recs, &deviceroster.Head{Seq: 0, Hash: root})
	if err != nil {
		t.Fatalf("Verify device roster for %s: %v", userID, err)
	}
	return testUser{
		userID:  userID,
		dev1:    d1,
		dev2:    d2,
		root:    root,
		records: recs,
		roster:  dr,
	}
}

func makeRosterMap(users ...testUser) UserRosters {
	byKey := make(map[rosterKey]*deviceroster.Roster, len(users))
	for _, u := range users {
		byKey[rosterKey{userID: u.userID, root: u.root}] = u.roster
	}
	return UserRostersFunc(func(userID string, root [32]byte) (*deviceroster.Roster, error) {
		r, ok := byKey[rosterKey{userID: userID, root: root}]
		if !ok {
			return nil, fmt.Errorf("no verified roster for %s (%x)", userID, root[:4])
		}
		return r, nil
	})
}

type orgChainBuilder struct {
	t       *testing.T
	orgID   string
	records []Record
	hashes  [][32]byte
	now     uint64
}

func newOrgChainBuilder(t *testing.T, orgID string) *orgChainBuilder {
	t.Helper()
	return &orgChainBuilder{t: t, orgID: orgID, now: 1700100000000}
}

func (b *orgChainBuilder) appendSigned(e Entry, key ed25519.PrivateKey) (Record, [32]byte) {
	b.t.Helper()
	e.Version = EntryVersion
	if e.OrganizationID == "" {
		e.OrganizationID = b.orgID
	}
	if len(b.records) > 0 {
		e.Seq = uint64(len(b.records))
		e.PrevHash = b.hashes[len(b.hashes)-1][:]
	}
	if e.CreatedAt == 0 {
		e.CreatedAt = b.now
		b.now += 1000
	}
	rec, err := Sign(e, key)
	if err != nil {
		b.t.Fatalf("Sign seq %d: %v", e.Seq, err)
	}
	h := EntryHash(rec.Entry)
	b.records = append(b.records, rec)
	b.hashes = append(b.hashes, h)
	return rec, h
}

func (b *orgChainBuilder) headAt(seq int) Head {
	b.t.Helper()
	return Head{Seq: uint64(seq), Hash: b.hashes[seq]}
}

func assertVerifyErr(t *testing.T, err error, wantSentinel error, wantSeq uint64) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error %v at seq %d, got nil", wantSentinel, wantSeq)
	}
	if !errors.Is(err, wantSentinel) {
		t.Fatalf("error = %v, want sentinel %v", err, wantSentinel)
	}
	var verr *VerificationError
	if !errors.As(err, &verr) {
		t.Fatalf("error %T (%v) does not match *VerificationError", err, err)
	}
	if verr.Seq != wantSeq {
		t.Fatalf("VerificationError.Seq = %d, want %d (err=%v)", verr.Seq, wantSeq, err)
	}
}

func TestOrgRosterEncodeDecodeAndSign(t *testing.T) {
	alice := makeTestUser(t, "user_alice", 0x11, 0, false)
	bob := makeTestUser(t, "user_bob", 0x21, 0, false)

	prev := sha256.Sum256([]byte("prev"))
	validEntries := []Entry{
		{
			Version:        0,
			OrganizationID: "org_1",
			Seq:            0,
			Kind:           KindFound,
			Subject:        Subject{UserID: alice.userID, Role: RoleAdmin, RosterRoot: alice.root[:]},
			CreatedAt:      1700100000000,
			SignerUserID:   alice.userID,
			SignerDeviceID: alice.dev1.id,
		},
		{
			Version:        EntryVersion,
			OrganizationID: "org_1",
			Seq:            1,
			PrevHash:       prev[:],
			Kind:           KindAddMember,
			Subject:        Subject{UserID: bob.userID, Role: RoleMember, RosterRoot: bob.root[:]},
			CreatedAt:      1700100001000,
			SignerUserID:   alice.userID,
			SignerDeviceID: alice.dev1.id,
		},
		{
			Version:        EntryVersion,
			OrganizationID: "org_1",
			Seq:            2,
			PrevHash:       prev[:],
			Kind:           KindSetRole,
			Subject:        Subject{UserID: bob.userID, Role: RoleAdmin},
			CreatedAt:      1700100002000,
			SignerUserID:   alice.userID,
			SignerDeviceID: alice.dev1.id,
		},
		{
			Version:        EntryVersion,
			OrganizationID: "org_1",
			Seq:            3,
			PrevHash:       prev[:],
			Kind:           KindRemoveMember,
			Subject:        Subject{UserID: bob.userID},
			CreatedAt:      1700100003000,
			SignerUserID:   alice.userID,
			SignerDeviceID: alice.dev1.id,
		},
	}

	for _, e := range validEntries {
		raw, err := Encode(e)
		if err != nil {
			t.Fatalf("Encode(%s): %v", e.Kind, err)
		}
		if !bytes.HasPrefix(raw, []byte(DomainEntry)) {
			t.Fatalf("Encode(%s) missing domain prefix", e.Kind)
		}
		if EntryHash(raw) != sha256.Sum256(raw) {
			t.Fatalf("EntryHash(%s) mismatch", e.Kind)
		}
		rec, err := Sign(e, alice.dev1.priv)
		if err != nil {
			t.Fatalf("Sign(%s): %v", e.Kind, err)
		}
		if !bytes.Equal(rec.Entry, raw) || !ed25519.Verify(alice.dev1.pub, rec.Entry, rec.Signature) {
			t.Fatalf("Sign(%s) produced invalid signature or bytes", e.Kind)
		}
		want := e
		if want.Version == 0 {
			want.Version = EntryVersion
		}
		dec, err := Decode(raw)
		if err != nil || !reflect.DeepEqual(dec, want) {
			t.Fatalf("Decode(%s) = (%+v, %v), want %+v", e.Kind, dec, err, want)
		}
		for i := range raw {
			raw[i] ^= 0xff
		}
		if !reflect.DeepEqual(dec, want) {
			t.Fatalf("Decode(%s) shared backing memory with raw slice", e.Kind)
		}
	}

	if _, err := Sign(validEntries[0], ed25519.PrivateKey([]byte("short"))); err == nil {
		t.Fatal("Sign accepted short private key")
	}

	badEntries := []struct {
		name  string
		entry Entry
	}{
		{"bad_version", Entry{Version: 2, OrganizationID: "org_1", Seq: 0, Kind: KindFound, Subject: Subject{UserID: "u", Role: RoleAdmin, RosterRoot: alice.root[:]}, SignerUserID: "u", SignerDeviceID: "d"}},
		{"empty_org", Entry{OrganizationID: "", Seq: 0, Kind: KindFound, Subject: Subject{UserID: "u", Role: RoleAdmin, RosterRoot: alice.root[:]}, SignerUserID: "u", SignerDeviceID: "d"}},
		{"invalid_utf8_org", Entry{OrganizationID: string([]byte{0xff}), Seq: 0, Kind: KindFound, Subject: Subject{UserID: "u", Role: RoleAdmin, RosterRoot: alice.root[:]}, SignerUserID: "u", SignerDeviceID: "d"}},
		{"empty_subject_user", Entry{OrganizationID: "org_1", Seq: 0, Kind: KindFound, Subject: Subject{UserID: "", Role: RoleAdmin, RosterRoot: alice.root[:]}, SignerUserID: "u", SignerDeviceID: "d"}},
		{"empty_signer_user", Entry{OrganizationID: "org_1", Seq: 0, Kind: KindFound, Subject: Subject{UserID: "u", Role: RoleAdmin, RosterRoot: alice.root[:]}, SignerUserID: "", SignerDeviceID: "d"}},
		{"empty_signer_device", Entry{OrganizationID: "org_1", Seq: 0, Kind: KindFound, Subject: Subject{UserID: "u", Role: RoleAdmin, RosterRoot: alice.root[:]}, SignerUserID: "u", SignerDeviceID: ""}},
		{"seq0_with_prev_hash", Entry{OrganizationID: "org_1", Seq: 0, PrevHash: prev[:], Kind: KindFound, Subject: Subject{UserID: "u", Role: RoleAdmin, RosterRoot: alice.root[:]}, SignerUserID: "u", SignerDeviceID: "d"}},
		{"seq1_without_prev_hash", Entry{OrganizationID: "org_1", Seq: 1, Kind: KindAddMember, Subject: Subject{UserID: "u", Role: RoleMember, RosterRoot: bob.root[:]}, SignerUserID: "a", SignerDeviceID: "d"}},
		{"empty_kind", Entry{OrganizationID: "org_1", Seq: 1, PrevHash: prev[:], Kind: "", Subject: Subject{UserID: "u", Role: RoleAdmin}, SignerUserID: "a", SignerDeviceID: "d"}},
		{"found_nonzero_seq", Entry{OrganizationID: "org_1", Seq: 1, PrevHash: prev[:], Kind: KindFound, Subject: Subject{UserID: "u", Role: RoleAdmin, RosterRoot: alice.root[:]}, SignerUserID: "u", SignerDeviceID: "d"}},
		{"found_bad_role", Entry{OrganizationID: "org_1", Seq: 0, Kind: KindFound, Subject: Subject{UserID: "u", Role: "owner", RosterRoot: alice.root[:]}, SignerUserID: "u", SignerDeviceID: "d"}},
		{"found_short_root", Entry{OrganizationID: "org_1", Seq: 0, Kind: KindFound, Subject: Subject{UserID: "u", Role: RoleAdmin, RosterRoot: []byte{1, 2}}, SignerUserID: "u", SignerDeviceID: "d"}},
		{"add_seq0", Entry{OrganizationID: "org_1", Seq: 0, Kind: KindAddMember, Subject: Subject{UserID: "u", Role: RoleMember, RosterRoot: bob.root[:]}, SignerUserID: "a", SignerDeviceID: "d"}},
		{"add_empty_root", Entry{OrganizationID: "org_1", Seq: 1, PrevHash: prev[:], Kind: KindAddMember, Subject: Subject{UserID: "u", Role: RoleMember}, SignerUserID: "a", SignerDeviceID: "d"}},
		{"set_role_seq0", Entry{OrganizationID: "org_1", Seq: 0, Kind: KindSetRole, Subject: Subject{UserID: "u", Role: RoleAdmin}, SignerUserID: "a", SignerDeviceID: "d"}},
		{"set_role_with_root", Entry{OrganizationID: "org_1", Seq: 1, PrevHash: prev[:], Kind: KindSetRole, Subject: Subject{UserID: "u", Role: RoleAdmin, RosterRoot: bob.root[:]}, SignerUserID: "a", SignerDeviceID: "d"}},
		{"remove_seq0", Entry{OrganizationID: "org_1", Seq: 0, Kind: KindRemoveMember, Subject: Subject{UserID: "u"}, SignerUserID: "a", SignerDeviceID: "d"}},
		{"remove_with_role", Entry{OrganizationID: "org_1", Seq: 1, PrevHash: prev[:], Kind: KindRemoveMember, Subject: Subject{UserID: "u", Role: RoleMember}, SignerUserID: "a", SignerDeviceID: "d"}},
		{"remove_with_root", Entry{OrganizationID: "org_1", Seq: 1, PrevHash: prev[:], Kind: KindRemoveMember, Subject: Subject{UserID: "u", RosterRoot: bob.root[:]}, SignerUserID: "a", SignerDeviceID: "d"}},
	}
	for _, tc := range badEntries {
		if _, err := Encode(tc.entry); !errors.Is(err, ErrInvalidEntry) {
			t.Fatalf("Encode(%s) err = %v, want ErrInvalidEntry", tc.name, err)
		}
	}

	unknownKindEntry := Entry{OrganizationID: "org_1", Seq: 1, PrevHash: prev[:], Kind: "promote", Subject: Subject{UserID: "u", Role: RoleAdmin}, SignerUserID: "a", SignerDeviceID: "d"}
	if _, err := Encode(unknownKindEntry); !errors.Is(err, ErrUnknownEntryKind) || errors.Is(err, ErrInvalidEntry) {
		t.Fatalf("Encode(unknown_kind) err = %v, want ErrUnknownEntryKind (and not ErrInvalidEntry)", err)
	}

	validRaw, err := Encode(validEntries[0])
	if err != nil {
		t.Fatalf("Encode valid: %v", err)
	}
	rawRejects := []struct {
		name string
		raw  []byte
	}{
		{"wrong_domain", append([]byte("wrong domain\x00"), validRaw[len(DomainEntry):]...)},
		{"truncated_len", validRaw[:len(DomainEntry)+2]},
		{"truncated_payload", validRaw[:len(validRaw)-1]},
		{"trailing_bytes", append(append([]byte(nil), validRaw...), 0x00)},
		{"bad_version_len", buildRawFields([]byte{1, 2}, []byte("org_1"), make([]byte, 8), nil, []byte("found"), []byte("u"), []byte("admin"), alice.root[:], make([]byte, 8), []byte("u"), []byte("d"))},
		{"bad_seq_len", buildRawFields([]byte{1}, []byte("org_1"), make([]byte, 4), nil, []byte("found"), []byte("u"), []byte("admin"), alice.root[:], make([]byte, 8), []byte("u"), []byte("d"))},
		{"bad_created_at_len", buildRawFields([]byte{1}, []byte("org_1"), make([]byte, 8), nil, []byte("found"), []byte("u"), []byte("admin"), alice.root[:], make([]byte, 4), []byte("u"), []byte("d"))},
	}
	for _, tc := range rawRejects {
		if _, err := Decode(tc.raw); !errors.Is(err, ErrInvalidEntry) {
			t.Fatalf("Decode(%s) err = %v, want ErrInvalidEntry", tc.name, err)
		}
	}
}

func buildRawFields(fields ...[]byte) []byte {
	buf := append([]byte(nil), DomainEntry...)
	for _, f := range fields {
		buf = binary.BigEndian.AppendUint32(buf, uint32(len(f)))
		buf = append(buf, f...)
	}
	return buf
}

func TestOrgRosterVerifyLifecycleAndDefensiveCopies(t *testing.T) {
	alice := makeTestUser(t, "user_alice", 0x11, 0x12, false)
	bob := makeTestUser(t, "user_bob", 0x21, 0, false)
	carol := makeTestUser(t, "user_carol", 0x31, 0, false)
	rosters := makeRosterMap(alice, bob, carol)

	cb := newOrgChainBuilder(t, "org_alpha")
	cb.appendSigned(Entry{
		Kind:           KindFound,
		Subject:        Subject{UserID: alice.userID, Role: RoleAdmin, RosterRoot: alice.root[:]},
		SignerUserID:   alice.userID,
		SignerDeviceID: alice.dev1.id,
	}, alice.dev1.priv)
	cb.appendSigned(Entry{
		Kind:           KindAddMember,
		Subject:        Subject{UserID: bob.userID, Role: RoleAdmin, RosterRoot: bob.root[:]},
		SignerUserID:   alice.userID,
		SignerDeviceID: alice.dev1.id,
	}, alice.dev1.priv)
	cb.appendSigned(Entry{
		Kind:           KindAddMember,
		Subject:        Subject{UserID: carol.userID, Role: RoleMember, RosterRoot: carol.root[:]},
		SignerUserID:   bob.userID,
		SignerDeviceID: bob.dev1.id,
	}, bob.dev1.priv)
	cb.appendSigned(Entry{
		Kind:           KindSetRole,
		Subject:        Subject{UserID: carol.userID, Role: RoleAdmin},
		SignerUserID:   bob.userID,
		SignerDeviceID: bob.dev1.id,
	}, bob.dev1.priv)
	cb.appendSigned(Entry{
		Kind:           KindSetRole,
		Subject:        Subject{UserID: carol.userID, Role: RoleAdmin},
		SignerUserID:   alice.userID,
		SignerDeviceID: alice.dev2.id,
	}, alice.dev2.priv)
	cb.appendSigned(Entry{
		Kind:           KindSetRole,
		Subject:        Subject{UserID: carol.userID, Role: RoleMember},
		SignerUserID:   carol.userID,
		SignerDeviceID: carol.dev1.id,
	}, carol.dev1.priv)
	cb.appendSigned(Entry{
		Kind:           KindRemoveMember,
		Subject:        Subject{UserID: carol.userID},
		SignerUserID:   bob.userID,
		SignerDeviceID: bob.dev1.id,
	}, bob.dev1.priv)
	cb.appendSigned(Entry{
		Kind:           KindAddMember,
		Subject:        Subject{UserID: carol.userID, Role: RoleMember, RosterRoot: carol.root[:]},
		SignerUserID:   bob.userID,
		SignerDeviceID: bob.dev1.id,
	}, bob.dev1.priv)
	cb.appendSigned(Entry{
		Kind:           KindRemoveMember,
		Subject:        Subject{UserID: bob.userID},
		SignerUserID:   bob.userID,
		SignerDeviceID: bob.dev1.id,
	}, bob.dev1.priv)

	roster, err := Verify("org_alpha", cb.records, nil, rosters)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if roster.OrganizationID() != "org_alpha" {
		t.Fatalf("OrganizationID = %q, want org_alpha", roster.OrganizationID())
	}
	if got, want := roster.Head(), cb.headAt(len(cb.records)-1); got != want {
		t.Fatalf("Head = %+v, want %+v", got, want)
	}
	if role, root, ok := roster.Role(alice.userID); !ok || role != RoleAdmin || root != alice.root {
		t.Fatalf("Role(alice) = (%q, %x, %v)", role, root, ok)
	}
	if _, _, ok := roster.Role(bob.userID); ok {
		t.Fatal("removed bob reported active")
	}
	if _, _, ok := roster.Role("user_unknown"); ok {
		t.Fatal("unknown user reported active")
	}

	members := roster.Members()
	wantMembers := []Member{
		{UserID: alice.userID, Role: RoleAdmin, RosterRoot: alice.root},
		{UserID: carol.userID, Role: RoleMember, RosterRoot: carol.root},
	}
	if !reflect.DeepEqual(members, wantMembers) {
		t.Fatalf("Members = %+v, want %+v", members, wantMembers)
	}
	members[0].Role = RoleMember
	members[0].RosterRoot[0] ^= 0xff
	if role, root, ok := roster.Role(alice.userID); !ok || role != RoleAdmin || root != alice.root {
		t.Fatalf("mutating Members() affected Roster: (%q, %x, %v)", role, root, ok)
	}
}

func TestOrgRosterVerifyErrors(t *testing.T) {
	alice := makeTestUser(t, "user_alice", 0x11, 0x12, false)
	aliceRevoked := makeTestUser(t, "user_alice", 0x11, 0x12, true)
	bob := makeTestUser(t, "user_bob", 0x21, 0, false)
	carol := makeTestUser(t, "user_carol", 0x31, 0, false)
	mallory := makeTestUser(t, "user_mallory", 0x91, 0, false)
	rosters := makeRosterMap(alice, bob, carol, mallory)

	cb := newOrgChainBuilder(t, "org_err")
	rec0, h0 := cb.appendSigned(Entry{
		Kind:           KindFound,
		Subject:        Subject{UserID: alice.userID, Role: RoleAdmin, RosterRoot: alice.root[:]},
		SignerUserID:   alice.userID,
		SignerDeviceID: alice.dev1.id,
	}, alice.dev1.priv)
	rec1, h1 := cb.appendSigned(Entry{
		Kind:           KindAddMember,
		Subject:        Subject{UserID: bob.userID, Role: RoleMember, RosterRoot: bob.root[:]},
		SignerUserID:   alice.userID,
		SignerDeviceID: alice.dev1.id,
	}, alice.dev1.priv)

	t.Run("empty_chain_unpinned", func(t *testing.T) {
		_, err := Verify("org_err", nil, nil, rosters)
		assertVerifyErr(t, err, ErrEmptyChain, 0)
	})
	t.Run("empty_chain_pinned", func(t *testing.T) {
		pin := Head{Seq: 0, Hash: h0}
		_, err := Verify("org_err", nil, &pin, rosters)
		assertVerifyErr(t, err, ErrRollback, 0)
	})
	t.Run("empty_org_id", func(t *testing.T) {
		_, err := Verify("", []Record{rec0}, nil, rosters)
		assertVerifyErr(t, err, ErrWrongOrganization, 0)
	})
	t.Run("wrong_org_id", func(t *testing.T) {
		_, err := Verify("org_other", []Record{rec0}, nil, rosters)
		assertVerifyErr(t, err, ErrWrongOrganization, 0)
	})
	t.Run("invalid_entry_bytes", func(t *testing.T) {
		_, err := Verify("org_err", []Record{rec0, {Entry: []byte("corrupt"), Signature: rec1.Signature}}, nil, rosters)
		assertVerifyErr(t, err, ErrInvalidEntry, 1)
	})
	t.Run("bad_signature_length", func(t *testing.T) {
		_, err := Verify("org_err", []Record{rec0, {Entry: rec1.Entry, Signature: rec1.Signature[:10]}}, nil, rosters)
		assertVerifyErr(t, err, ErrBadSignature, 1)
	})
	t.Run("bad_signature_altered_byte", func(t *testing.T) {
		tampered := append([]byte(nil), rec1.Entry...)
		idx := bytes.Index(tampered, []byte("user_bob"))
		tampered[idx+len("user_bob")-1] = 'c'
		_, err := Verify("org_err", []Record{rec0, {Entry: tampered, Signature: rec1.Signature}}, nil, rosters)
		assertVerifyErr(t, err, ErrBadSignature, 1)
	})
	t.Run("bad_sequence", func(t *testing.T) {
		_, err := Verify("org_err", []Record{rec1, rec0}, nil, rosters)
		assertVerifyErr(t, err, ErrBadSequence, 0)
	})
	t.Run("bad_prev_hash", func(t *testing.T) {
		wrongPrev := h0
		wrongPrev[0] ^= 0xff
		badRec, err := Sign(Entry{
			OrganizationID: "org_err",
			Seq:            1,
			PrevHash:       wrongPrev[:],
			Kind:           KindAddMember,
			Subject:        Subject{UserID: bob.userID, Role: RoleMember, RosterRoot: bob.root[:]},
			CreatedAt:      1700100001000,
			SignerUserID:   alice.userID,
			SignerDeviceID: alice.dev1.id,
		}, alice.dev1.priv)
		if err != nil {
			t.Fatalf("Sign: %v", err)
		}
		_, err = Verify("org_err", []Record{rec0, badRec}, nil, rosters)
		assertVerifyErr(t, err, ErrBadPrevHash, 1)
	})
	t.Run("invalid_found_member_role", func(t *testing.T) {
		badFound, _ := Sign(Entry{
			OrganizationID: "org_err",
			Seq:            0,
			Kind:           KindFound,
			Subject:        Subject{UserID: alice.userID, Role: RoleMember, RosterRoot: alice.root[:]},
			CreatedAt:      1700100000000,
			SignerUserID:   alice.userID,
			SignerDeviceID: alice.dev1.id,
		}, alice.dev1.priv)
		_, err := Verify("org_err", []Record{badFound}, nil, rosters)
		assertVerifyErr(t, err, ErrInvalidFound, 0)
	})
	t.Run("invalid_found_signer_mismatch", func(t *testing.T) {
		badFound, _ := Sign(Entry{
			OrganizationID: "org_err",
			Seq:            0,
			Kind:           KindFound,
			Subject:        Subject{UserID: alice.userID, Role: RoleAdmin, RosterRoot: alice.root[:]},
			CreatedAt:      1700100000000,
			SignerUserID:   bob.userID,
			SignerDeviceID: bob.dev1.id,
		}, bob.dev1.priv)
		_, err := Verify("org_err", []Record{badFound}, nil, rosters)
		assertVerifyErr(t, err, ErrInvalidFound, 0)
	})
	t.Run("unauthorized_outsider_signer", func(t *testing.T) {
		inj, _ := Sign(Entry{
			OrganizationID: "org_err",
			Seq:            1,
			PrevHash:       h0[:],
			Kind:           KindAddMember,
			Subject:        Subject{UserID: carol.userID, Role: RoleMember, RosterRoot: carol.root[:]},
			CreatedAt:      1700100001000,
			SignerUserID:   mallory.userID,
			SignerDeviceID: mallory.dev1.id,
		}, mallory.dev1.priv)
		_, err := Verify("org_err", []Record{rec0, inj}, nil, rosters)
		assertVerifyErr(t, err, ErrUnauthorizedSigner, 1)
	})
	t.Run("unauthorized_unknown_device", func(t *testing.T) {
		unknownDev := makeTestDevice(t, 0xaa)
		badRec, _ := Sign(Entry{
			OrganizationID: "org_err",
			Seq:            1,
			PrevHash:       h0[:],
			Kind:           KindAddMember,
			Subject:        Subject{UserID: carol.userID, Role: RoleMember, RosterRoot: carol.root[:]},
			CreatedAt:      1700100001000,
			SignerUserID:   alice.userID,
			SignerDeviceID: unknownDev.id,
		}, unknownDev.priv)
		_, err := Verify("org_err", []Record{rec0, badRec}, nil, rosters)
		assertVerifyErr(t, err, ErrUnauthorizedSigner, 1)
	})
	t.Run("unauthorized_legacy_device_without_signing_key", func(t *testing.T) {
		sealPriv, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{0x77}, 32))
		if err != nil {
			t.Fatalf("x25519: %v", err)
		}
		sealPub := sealPriv.PublicKey().Bytes()
		legacyID, err := deviceroster.LegacyDeviceID(sealPub)
		if err != nil {
			t.Fatalf("LegacyDeviceID: %v", err)
		}
		lastHash := deviceroster.EntryHash(alice.records[len(alice.records)-1].Entry)
		legacyAdd, err := deviceroster.Sign(deviceroster.Entry{
			Version:    deviceroster.EntryVersion,
			UserScope:  alice.userID,
			Seq:        uint64(len(alice.records)),
			PrevHash:   lastHash[:],
			Kind:       deviceroster.KindAdd,
			DeviceID:   legacyID,
			DeviceKind: deviceroster.DeviceKindBrowser,
			Label:      "legacy",
			SealingPub: sealPub,
			CreatedAt:  1700000005000,
			Signer:     alice.dev1.id,
		}, alice.dev1.priv)
		if err != nil {
			t.Fatalf("Sign legacy add: %v", err)
		}
		drWithLegacy, err := deviceroster.Verify(alice.userID, append(append([]deviceroster.Record(nil), alice.records...), legacyAdd), &deviceroster.Head{Seq: 0, Hash: alice.root})
		if err != nil {
			t.Fatalf("Verify legacy roster: %v", err)
		}
		legacyRosters := UserRostersFunc(func(userID string, root [32]byte) (*deviceroster.Roster, error) {
			if userID == alice.userID && root == alice.root {
				return drWithLegacy, nil
			}
			return nil, errors.New("not found")
		})
		badRec, _ := Sign(Entry{
			OrganizationID: "org_err",
			Seq:            1,
			PrevHash:       h0[:],
			Kind:           KindAddMember,
			Subject:        Subject{UserID: carol.userID, Role: RoleMember, RosterRoot: carol.root[:]},
			CreatedAt:      1700100001000,
			SignerUserID:   alice.userID,
			SignerDeviceID: legacyID,
		}, alice.dev1.priv)
		_, err = Verify("org_err", []Record{rec0, badRec}, nil, legacyRosters)
		assertVerifyErr(t, err, ErrUnauthorizedSigner, 1)
	})
	t.Run("signer_hosted_service_rejected", func(t *testing.T) {
		gwPriv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x78}, ed25519.SeedSize))
		gwPub := gwPriv.Public().(ed25519.PublicKey)
		gwID, err := deviceroster.DeviceID(gwPub)
		if err != nil {
			t.Fatalf("DeviceID: %v", err)
		}
		lastHash := deviceroster.EntryHash(alice.records[len(alice.records)-1].Entry)
		gwAdd, err := deviceroster.Sign(deviceroster.Entry{
			Version:    deviceroster.EntryVersion,
			UserScope:  alice.userID,
			Seq:        uint64(len(alice.records)),
			PrevHash:   lastHash[:],
			Kind:       deviceroster.KindAdd,
			DeviceID:   gwID,
			DeviceKind: deviceroster.DeviceKindHostedService,
			Label:      "Gateway",
			SigningPub: gwPub,
			SealingPub: bytes.Repeat([]byte{0x79}, deviceroster.SealingKeySize),
			CreatedAt:  1700000006000,
			Signer:     alice.dev1.id,
		}, alice.dev1.priv)
		if err != nil {
			t.Fatalf("Sign hosted-service add: %v", err)
		}
		drWithGW, err := deviceroster.Verify(alice.userID, append(append([]deviceroster.Record(nil), alice.records...), gwAdd), &deviceroster.Head{Seq: 0, Hash: alice.root})
		if err != nil {
			t.Fatalf("Verify roster with hosted service: %v", err)
		}
		gwRosters := UserRostersFunc(func(userID string, root [32]byte) (*deviceroster.Roster, error) {
			if userID == alice.userID && root == alice.root {
				return drWithGW, nil
			}
			return nil, errors.New("not found")
		})
		badRec, err := Sign(Entry{
			OrganizationID: "org_err",
			Seq:            1,
			PrevHash:       h0[:],
			Kind:           KindAddMember,
			Subject:        Subject{UserID: carol.userID, Role: RoleMember, RosterRoot: carol.root[:]},
			CreatedAt:      1700100001000,
			SignerUserID:   alice.userID,
			SignerDeviceID: gwID,
		}, gwPriv)
		if err != nil {
			t.Fatalf("Sign org entry with hosted service: %v", err)
		}
		_, err = Verify("org_err", []Record{rec0, badRec}, nil, gwRosters)
		assertVerifyErr(t, err, ErrUnauthorizedSigner, 1)
	})
	t.Run("signer_not_admin", func(t *testing.T) {
		badRec, _ := Sign(Entry{
			OrganizationID: "org_err",
			Seq:            2,
			PrevHash:       h1[:],
			Kind:           KindAddMember,
			Subject:        Subject{UserID: carol.userID, Role: RoleMember, RosterRoot: carol.root[:]},
			CreatedAt:      1700100002000,
			SignerUserID:   bob.userID,
			SignerDeviceID: bob.dev1.id,
		}, bob.dev1.priv)
		_, err := Verify("org_err", []Record{rec0, rec1, badRec}, nil, rosters)
		assertVerifyErr(t, err, ErrSignerNotAdmin, 2)
	})
	t.Run("signer_removed", func(t *testing.T) {
		addBobAdmin, _ := Sign(Entry{
			OrganizationID: "org_err",
			Seq:            1,
			PrevHash:       h0[:],
			Kind:           KindAddMember,
			Subject:        Subject{UserID: bob.userID, Role: RoleAdmin, RosterRoot: bob.root[:]},
			CreatedAt:      1700100001000,
			SignerUserID:   alice.userID,
			SignerDeviceID: alice.dev1.id,
		}, alice.dev1.priv)
		hAdd := EntryHash(addBobAdmin.Entry)
		remAlice, _ := Sign(Entry{
			OrganizationID: "org_err",
			Seq:            2,
			PrevHash:       hAdd[:],
			Kind:           KindRemoveMember,
			Subject:        Subject{UserID: alice.userID},
			CreatedAt:      1700100002000,
			SignerUserID:   bob.userID,
			SignerDeviceID: bob.dev1.id,
		}, bob.dev1.priv)
		hRem := EntryHash(remAlice.Entry)
		aliceAfterRem, _ := Sign(Entry{
			OrganizationID: "org_err",
			Seq:            3,
			PrevHash:       hRem[:],
			Kind:           KindAddMember,
			Subject:        Subject{UserID: carol.userID, Role: RoleMember, RosterRoot: carol.root[:]},
			CreatedAt:      1700100003000,
			SignerUserID:   alice.userID,
			SignerDeviceID: alice.dev1.id,
		}, alice.dev1.priv)
		_, err := Verify("org_err", []Record{rec0, addBobAdmin, remAlice, aliceAfterRem}, nil, rosters)
		assertVerifyErr(t, err, ErrSignerRemoved, 3)
	})
	t.Run("signer_device_revoked", func(t *testing.T) {
		revokedRosters := makeRosterMap(aliceRevoked, bob)
		_, err := Verify("org_err", []Record{rec0, rec1}, nil, revokedRosters)
		assertVerifyErr(t, err, ErrSignerDeviceRevoked, 0)
	})
	t.Run("roster_unavailable_variants", func(t *testing.T) {
		_, err := Verify("org_err", []Record{rec0}, nil, nil)
		assertVerifyErr(t, err, ErrRosterUnavailable, 0)

		var nilFn UserRostersFunc
		_, err = Verify("org_err", []Record{rec0}, nil, nilFn)
		assertVerifyErr(t, err, ErrRosterUnavailable, 0)

		cause := errors.New("storage offline")
		_, err = Verify("org_err", []Record{rec0}, nil, UserRostersFunc(func(string, [32]byte) (*deviceroster.Roster, error) {
			return nil, cause
		}))
		assertVerifyErr(t, err, ErrRosterUnavailable, 0)
		if !errors.Is(err, cause) {
			t.Fatalf("expected error to wrap cause %v, got %v", cause, err)
		}

		_, err = Verify("org_err", []Record{rec0}, nil, UserRostersFunc(func(string, [32]byte) (*deviceroster.Roster, error) {
			return nil, nil
		}))
		assertVerifyErr(t, err, ErrRosterUnavailable, 0)

		_, err = Verify("org_err", []Record{rec0}, nil, UserRostersFunc(func(string, [32]byte) (*deviceroster.Roster, error) {
			return &deviceroster.Roster{}, nil
		}))
		assertVerifyErr(t, err, ErrRosterUnavailable, 0)

		spoofedUserRec, err := Sign(Entry{
			OrganizationID: "org_err",
			Seq:            1,
			PrevHash:       h0[:],
			Kind:           KindAddMember,
			Subject:        Subject{UserID: carol.userID, Role: RoleMember, RosterRoot: carol.root[:]},
			CreatedAt:      1700100001000,
			SignerUserID:   alice.userID,
			SignerDeviceID: bob.dev1.id,
		}, bob.dev1.priv)
		if err != nil {
			t.Fatalf("Sign spoofed user entry: %v", err)
		}
		wrongScopeRosters := UserRostersFunc(func(userID string, root [32]byte) (*deviceroster.Roster, error) {
			if userID == alice.userID && root == alice.root {
				return bob.roster, nil
			}
			return rosters.UserRoster(userID, root)
		})
		_, err = Verify("org_err", []Record{rec0}, nil, wrongScopeRosters)
		assertVerifyErr(t, err, ErrRosterUnavailable, 0)

		pin0 := Head{Seq: 0, Hash: h0}
		_, err = Verify("org_err", []Record{rec0, spoofedUserRec}, &pin0, wrongScopeRosters)
		assertVerifyErr(t, err, ErrRosterUnavailable, 1)

		aliceAltRoot := makeTestUser(t, alice.userID, 0x71, 0, false)
		altRootRec, err := Sign(Entry{
			OrganizationID: "org_err",
			Seq:            1,
			PrevHash:       h0[:],
			Kind:           KindAddMember,
			Subject:        Subject{UserID: carol.userID, Role: RoleMember, RosterRoot: carol.root[:]},
			CreatedAt:      1700100001000,
			SignerUserID:   alice.userID,
			SignerDeviceID: aliceAltRoot.dev1.id,
		}, aliceAltRoot.dev1.priv)
		if err != nil {
			t.Fatalf("Sign alt-root entry: %v", err)
		}
		wrongRootRosters := UserRostersFunc(func(userID string, root [32]byte) (*deviceroster.Roster, error) {
			if userID == alice.userID {
				return aliceAltRoot.roster, nil
			}
			return rosters.UserRoster(userID, root)
		})
		_, err = Verify("org_err", []Record{rec0, altRootRec}, &pin0, wrongRootRosters)
		assertVerifyErr(t, err, ErrRosterUnavailable, 1)
	})
	t.Run("member_already_exists", func(t *testing.T) {
		dup, _ := Sign(Entry{
			OrganizationID: "org_err",
			Seq:            2,
			PrevHash:       h1[:],
			Kind:           KindAddMember,
			Subject:        Subject{UserID: bob.userID, Role: RoleAdmin, RosterRoot: bob.root[:]},
			CreatedAt:      1700100002000,
			SignerUserID:   alice.userID,
			SignerDeviceID: alice.dev1.id,
		}, alice.dev1.priv)
		_, err := Verify("org_err", []Record{rec0, rec1, dup}, nil, rosters)
		assertVerifyErr(t, err, ErrMemberAlreadyExists, 2)
	})
	t.Run("member_not_found", func(t *testing.T) {
		setUnknown, _ := Sign(Entry{
			OrganizationID: "org_err",
			Seq:            1,
			PrevHash:       h0[:],
			Kind:           KindSetRole,
			Subject:        Subject{UserID: carol.userID, Role: RoleAdmin},
			CreatedAt:      1700100001000,
			SignerUserID:   alice.userID,
			SignerDeviceID: alice.dev1.id,
		}, alice.dev1.priv)
		_, err := Verify("org_err", []Record{rec0, setUnknown}, nil, rosters)
		assertVerifyErr(t, err, ErrMemberNotFound, 1)

		remUnknown, _ := Sign(Entry{
			OrganizationID: "org_err",
			Seq:            1,
			PrevHash:       h0[:],
			Kind:           KindRemoveMember,
			Subject:        Subject{UserID: carol.userID},
			CreatedAt:      1700100001000,
			SignerUserID:   alice.userID,
			SignerDeviceID: alice.dev1.id,
		}, alice.dev1.priv)
		_, err = Verify("org_err", []Record{rec0, remUnknown}, nil, rosters)
		assertVerifyErr(t, err, ErrMemberNotFound, 1)
	})
	t.Run("last_admin_removal_and_demotion", func(t *testing.T) {
		remLast, _ := Sign(Entry{
			OrganizationID: "org_err",
			Seq:            1,
			PrevHash:       h0[:],
			Kind:           KindRemoveMember,
			Subject:        Subject{UserID: alice.userID},
			CreatedAt:      1700100001000,
			SignerUserID:   alice.userID,
			SignerDeviceID: alice.dev1.id,
		}, alice.dev1.priv)
		_, err := Verify("org_err", []Record{rec0, remLast}, nil, rosters)
		assertVerifyErr(t, err, ErrLastAdmin, 1)

		demoteLast, _ := Sign(Entry{
			OrganizationID: "org_err",
			Seq:            1,
			PrevHash:       h0[:],
			Kind:           KindSetRole,
			Subject:        Subject{UserID: alice.userID, Role: RoleMember},
			CreatedAt:      1700100001000,
			SignerUserID:   alice.userID,
			SignerDeviceID: alice.dev1.id,
		}, alice.dev1.priv)
		_, err = Verify("org_err", []Record{rec0, demoteLast}, nil, rosters)
		assertVerifyErr(t, err, ErrLastAdmin, 1)
	})
}

func TestOrgRosterVerifyPinnedHeadInvariants(t *testing.T) {
	aliceRevoked := makeTestUser(t, "user_alice", 0x11, 0x12, true)
	bob := makeTestUser(t, "user_bob", 0x21, 0, false)
	carol := makeTestUser(t, "user_carol", 0x31, 0, false)

	cb := newOrgChainBuilder(t, "org_pin")
	cb.appendSigned(Entry{
		Kind:           KindFound,
		Subject:        Subject{UserID: aliceRevoked.userID, Role: RoleAdmin, RosterRoot: aliceRevoked.root[:]},
		SignerUserID:   aliceRevoked.userID,
		SignerDeviceID: aliceRevoked.dev1.id,
	}, aliceRevoked.dev1.priv)
	cb.appendSigned(Entry{
		Kind:           KindAddMember,
		Subject:        Subject{UserID: bob.userID, Role: RoleAdmin, RosterRoot: bob.root[:]},
		SignerUserID:   aliceRevoked.userID,
		SignerDeviceID: aliceRevoked.dev1.id,
	}, aliceRevoked.dev1.priv)
	pinAt1 := cb.headAt(1)
	cb.appendSigned(Entry{
		Kind:           KindAddMember,
		Subject:        Subject{UserID: carol.userID, Role: RoleMember, RosterRoot: carol.root[:]},
		SignerUserID:   bob.userID,
		SignerDeviceID: bob.dev1.id,
	}, bob.dev1.priv)

	base := makeRosterMap(aliceRevoked, bob, carol)
	var lookups []string
	counting := UserRostersFunc(func(userID string, root [32]byte) (*deviceroster.Roster, error) {
		lookups = append(lookups, userID)
		return base.UserRoster(userID, root)
	})

	roster, err := Verify("org_pin", cb.records, &pinAt1, counting)
	if err != nil {
		t.Fatalf("Verify with pinned head failed: %v", err)
	}
	if !reflect.DeepEqual(lookups, []string{bob.userID}) {
		t.Fatalf("roster lookups = %v, want only [%s] (above pinned head)", lookups, bob.userID)
	}
	if roster.Head() != cb.headAt(2) {
		t.Fatalf("head = %+v, want %+v", roster.Head(), cb.headAt(2))
	}

	pinAt2 := cb.headAt(2)
	if _, err := Verify("org_pin", cb.records, &pinAt2, nil); err != nil {
		t.Fatalf("Verify at exact tip with nil rosters failed: %v", err)
	}

	_, err = Verify("org_pin", cb.records[:1], &pinAt1, base)
	assertVerifyErr(t, err, ErrRollback, 1)

	forkAt1, _ := Sign(Entry{
		OrganizationID: "org_pin",
		Seq:            1,
		PrevHash:       cb.hashes[0][:],
		Kind:           KindAddMember,
		Subject:        Subject{UserID: carol.userID, Role: RoleMember, RosterRoot: carol.root[:]},
		CreatedAt:      1700100001500,
		SignerUserID:   aliceRevoked.userID,
		SignerDeviceID: aliceRevoked.dev1.id,
	}, aliceRevoked.dev1.priv)
	_, err = Verify("org_pin", []Record{cb.records[0], forkAt1}, &pinAt1, base)
	assertVerifyErr(t, err, ErrFork, 1)

	tampered0 := append([]byte(nil), cb.records[0].Entry...)
	tampered0[len(tampered0)-1] ^= 0x01
	_, err = Verify("org_pin", []Record{{Entry: tampered0, Signature: cb.records[0].Signature}, cb.records[1]}, &pinAt1, base)
	assertVerifyErr(t, err, ErrBadPrevHash, 1)

	revokedAbovePin, _ := Sign(Entry{
		OrganizationID: "org_pin",
		Seq:            2,
		PrevHash:       cb.hashes[1][:],
		Kind:           KindAddMember,
		Subject:        Subject{UserID: carol.userID, Role: RoleMember, RosterRoot: carol.root[:]},
		CreatedAt:      1700100002500,
		SignerUserID:   aliceRevoked.userID,
		SignerDeviceID: aliceRevoked.dev1.id,
	}, aliceRevoked.dev1.priv)
	_, err = Verify("org_pin", []Record{cb.records[0], cb.records[1], revokedAbovePin}, &pinAt1, base)
	assertVerifyErr(t, err, ErrSignerDeviceRevoked, 2)

	badFound, _ := Sign(Entry{
		OrganizationID: "org_pin",
		Seq:            0,
		Kind:           KindFound,
		Subject:        Subject{UserID: aliceRevoked.userID, Role: RoleMember, RosterRoot: aliceRevoked.root[:]},
		CreatedAt:      1700100000000,
		SignerUserID:   aliceRevoked.userID,
		SignerDeviceID: aliceRevoked.dev1.id,
	}, aliceRevoked.dev1.priv)
	badPin := Head{Seq: 0, Hash: EntryHash(badFound.Entry)}
	_, err = Verify("org_pin", []Record{badFound}, &badPin, nil)
	assertVerifyErr(t, err, ErrInvalidFound, 0)
}

func TestOrgRosterVerificationErrorUnwrapAndFormat(t *testing.T) {
	cause := errors.New("disk io")
	e1 := &VerificationError{Seq: 3, Err: ErrRosterUnavailable, Cause: cause, Detail: "lookup"}
	if !errors.Is(e1, ErrRosterUnavailable) || !errors.Is(e1, cause) {
		t.Fatalf("Unwrap failed for e1: %v", e1)
	}
	if e1.Error() == "" {
		t.Fatal("empty error string for e1")
	}

	e2 := &VerificationError{Seq: 1, Err: ErrFork}
	if !errors.Is(e2, ErrFork) || e2.Error() == "" {
		t.Fatalf("e2 invalid: %v", e2)
	}

	e3 := &VerificationError{Seq: 0, Cause: cause}
	if !errors.Is(e3, cause) || e3.Error() == "" {
		t.Fatalf("e3 invalid: %v", e3)
	}

	e4 := &VerificationError{}
	if len(e4.Unwrap()) != 0 || e4.Error() == "" {
		t.Fatalf("e4 invalid: %v", e4)
	}
}

func TestOrgRosterVerifyUnknownEntryKindFailsClosedWithUpgradeSentinel(t *testing.T) {
	alice := makeTestUser(t, "user_alice", 0x51, 0, false)
	rosters := makeRosterMap(alice)

	cb := newOrgChainBuilder(t, "org_upgrade")
	cb.appendSigned(Entry{
		Kind:           KindFound,
		Subject:        Subject{UserID: alice.userID, Role: RoleAdmin, RosterRoot: alice.root[:]},
		SignerUserID:   alice.userID,
		SignerDeviceID: alice.dev1.id,
	}, alice.dev1.priv)

	var seqRaw [8]byte
	binary.BigEndian.PutUint64(seqRaw[:], 1)
	var createdRaw [8]byte
	binary.BigEndian.PutUint64(createdRaw[:], 1700100001000)
	unknownRaw := buildRawFields(
		[]byte{EntryVersion},
		[]byte("org_upgrade"),
		seqRaw[:],
		cb.hashes[0][:],
		[]byte("future_org_action"),
		[]byte(alice.userID),
		[]byte(RoleAdmin),
		nil,
		createdRaw[:],
		[]byte(alice.userID),
		[]byte(alice.dev1.id),
	)
	unknownRec := Record{
		Entry:     unknownRaw,
		Signature: ed25519.Sign(alice.dev1.priv, unknownRaw),
	}

	roster, err := Verify("org_upgrade", []Record{cb.records[0], unknownRec}, nil, rosters)
	if roster != nil {
		t.Fatalf("Verify returned roster %+v on unknown entry kind, want nil", roster)
	}
	assertVerifyErr(t, err, ErrUnknownEntryKind, 1)
	if errors.Is(err, ErrInvalidEntry) {
		t.Fatalf("Verify err = %v, must not match ErrInvalidEntry", err)
	}
	msg := err.Error()
	if !strings.Contains(msg, "older than the organization roster") || !strings.Contains(msg, "must be upgraded") {
		t.Fatalf("Verify err %q does not explain that boss must be upgraded", msg)
	}
	if !strings.Contains(msg, `unknown kind "future_org_action"`) {
		t.Fatalf("Verify err %q does not include unknown kind as detail", msg)
	}

	// Forged or unlinked unknown-kind entries must fail tampering checks instead of
	// telling the user to upgrade.
	badSigRec := Record{Entry: unknownRaw, Signature: make([]byte, ed25519.SignatureSize)}
	_, err = Verify("org_upgrade", []Record{cb.records[0], badSigRec}, nil, rosters)
	assertVerifyErr(t, err, ErrBadSignature, 1)

	wrongPrev := [32]byte{0xbe, 0xef}
	unlinkedRaw := buildRawFields(
		[]byte{EntryVersion},
		[]byte("org_upgrade"),
		seqRaw[:],
		wrongPrev[:],
		[]byte("future_org_action"),
		[]byte(alice.userID),
		[]byte(RoleAdmin),
		nil,
		createdRaw[:],
		[]byte(alice.userID),
		[]byte(alice.dev1.id),
	)
	unlinkedRec := Record{Entry: unlinkedRaw, Signature: ed25519.Sign(alice.dev1.priv, unlinkedRaw)}
	_, err = Verify("org_upgrade", []Record{cb.records[0], unlinkedRec}, nil, rosters)
	assertVerifyErr(t, err, ErrBadPrevHash, 1)

	emptyKindRaw := buildRawFields(
		[]byte{EntryVersion},
		[]byte("org_upgrade"),
		seqRaw[:],
		cb.hashes[0][:],
		[]byte(""),
		[]byte(alice.userID),
		[]byte(RoleAdmin),
		nil,
		createdRaw[:],
		[]byte(alice.userID),
		[]byte(alice.dev1.id),
	)
	emptyKindRec := Record{
		Entry:     emptyKindRaw,
		Signature: ed25519.Sign(alice.dev1.priv, emptyKindRaw),
	}
	_, err = Verify("org_upgrade", []Record{cb.records[0], emptyKindRec}, nil, rosters)
	assertVerifyErr(t, err, ErrInvalidEntry, 1)

	state := newVerifyState(1)
	if err := state.apply(Entry{Seq: 1, Kind: ""}, emptyKindRec, rosters, applyReplayOnly); !errors.Is(err, ErrInvalidEntry) {
		t.Fatalf("verifyState.apply(empty) err = %v, want ErrInvalidEntry", err)
	}
}

func TestOrgRosterVerifyUnknownEntryKindRejectsRefoundSpoofing(t *testing.T) {
	const orgID = "org_f14"
	alice := makeTestUser(t, "user_alice", 0x61, 0, false)
	evil := makeTestUser(t, "user_evil", 0x62, 0, false)
	evilReset, evilResetDev := resetTestUser(t, evil, 0x63)

	cb := newOrgChainBuilder(t, orgID)
	cb.appendSigned(Entry{
		Kind:           KindFound,
		Subject:        Subject{UserID: alice.userID, Role: RoleAdmin, RosterRoot: alice.root[:]},
		SignerUserID:   alice.userID,
		SignerDeviceID: alice.dev1.id,
	}, alice.dev1.priv)
	pin0 := cb.headAt(0)

	makeUnknown := func(seq uint64, prev [32]byte, signerUser string, signerDev testDevice) Record {
		var seqRaw, createdRaw [8]byte
		binary.BigEndian.PutUint64(seqRaw[:], seq)
		binary.BigEndian.PutUint64(createdRaw[:], 1700100010000+seq)
		raw := buildRawFields(
			[]byte{EntryVersion},
			[]byte(orgID),
			seqRaw[:],
			prev[:],
			[]byte("future_org_action"),
			[]byte(signerUser),
			[]byte(RoleAdmin),
			nil,
			createdRaw[:],
			[]byte(signerUser),
			[]byte(signerDev.id),
		)
		return Record{Entry: raw, Signature: ed25519.Sign(signerDev.priv, raw)}
	}

	t.Run("trailing_dummy_refound_cannot_bypass_sig_check", func(t *testing.T) {
		addEvilRaw, err := Encode(Entry{
			OrganizationID: orgID,
			Seq:            1,
			PrevHash:       pin0.Hash[:],
			Kind:           KindAddMember,
			Subject:        Subject{UserID: evil.userID, Role: RoleAdmin, RosterRoot: evil.root[:]},
			CreatedAt:      1700100001000,
			SignerUserID:   alice.userID,
			SignerDeviceID: alice.dev1.id,
		})
		if err != nil {
			t.Fatalf("Encode addEvil: %v", err)
		}
		addEvilDummy := Record{Entry: addEvilRaw, Signature: make([]byte, ed25519.SignatureSize)}
		unknownByEvil := makeUnknown(2, EntryHash(addEvilDummy.Entry), evil.userID, evil.dev1)
		unknownHash := EntryHash(unknownByEvil.Entry)
		dummyRefoundRaw, err := Encode(Entry{
			OrganizationID: orgID,
			Seq:            3,
			PrevHash:       unknownHash[:],
			Kind:           KindRefound,
			Subject:        Subject{UserID: evil.userID, Role: RoleAdmin, RosterRoot: evil.root[:]},
			CreatedAt:      1700100003000,
			SignerUserID:   evil.userID,
			SignerDeviceID: evil.dev1.id,
		})
		if err != nil {
			t.Fatalf("Encode dummyRefound: %v", err)
		}
		dummyRefound := Record{Entry: dummyRefoundRaw, Signature: make([]byte, ed25519.SignatureSize)}

		records := []Record{cb.records[0], addEvilDummy, unknownByEvil, dummyRefound}
		rosters := makeRosterMap(alice, evil)

		_, err = Verify(orgID, records, &pin0, rosters)
		assertVerifyErr(t, err, ErrBadSignature, 1)
		if errors.Is(err, ErrUnknownEntryKind) {
			t.Fatalf("Verify must not return ErrUnknownEntryKind, got %v", err)
		}
		_, err = Verify(orgID, records, nil, rosters)
		assertVerifyErr(t, err, ErrBadSignature, 1)
		if errors.Is(err, ErrUnknownEntryKind) {
			t.Fatalf("Verify(unpinned) must not return ErrUnknownEntryKind, got %v", err)
		}
	})

	t.Run("pending_refound_cannot_spoof_upgrade", func(t *testing.T) {
		addEvilRaw, err := Encode(Entry{
			OrganizationID: orgID,
			Seq:            1,
			PrevHash:       pin0.Hash[:],
			Kind:           KindAddMember,
			Subject:        Subject{UserID: evil.userID, Role: RoleAdmin, RosterRoot: evil.root[:]},
			CreatedAt:      1700100001000,
			SignerUserID:   alice.userID,
			SignerDeviceID: alice.dev1.id,
		})
		if err != nil {
			t.Fatalf("Encode addEvil: %v", err)
		}
		addEvilDummy := Record{Entry: addEvilRaw, Signature: make([]byte, ed25519.SignatureSize)}
		addEvilHash := EntryHash(addEvilDummy.Entry)
		removeAliceRaw, err := Encode(Entry{
			OrganizationID: orgID,
			Seq:            2,
			PrevHash:       addEvilHash[:],
			Kind:           KindRemoveMember,
			Subject:        Subject{UserID: alice.userID},
			CreatedAt:      1700100002000,
			SignerUserID:   evil.userID,
			SignerDeviceID: evil.dev1.id,
		})
		if err != nil {
			t.Fatalf("Encode removeAlice: %v", err)
		}
		removeAliceDummy := Record{Entry: removeAliceRaw, Signature: make([]byte, ed25519.SignatureSize)}
		removeAliceHash := EntryHash(removeAliceDummy.Entry)
		evilRefoundRec, err := Sign(Entry{
			OrganizationID: orgID,
			Seq:            3,
			PrevHash:       removeAliceHash[:],
			Kind:           KindRefound,
			Subject:        Subject{UserID: evil.userID, Role: RoleAdmin, RosterRoot: evilReset.root[:]},
			CreatedAt:      1700100003000,
			SignerUserID:   evil.userID,
			SignerDeviceID: evilResetDev.id,
		}, evilResetDev.priv)
		if err != nil {
			t.Fatalf("Sign evilRefound: %v", err)
		}
		unknownByEvil := makeUnknown(4, EntryHash(evilRefoundRec.Entry), evil.userID, evilResetDev)

		records := []Record{cb.records[0], addEvilDummy, removeAliceDummy, evilRefoundRec, unknownByEvil}
		rosters := makeRosterMap(alice, evilReset)

		_, err = Verify(orgID, records, &pin0, rosters)
		assertVerifyErr(t, err, ErrUntrustedRefound, 3)
		if errors.Is(err, ErrUnknownEntryKind) {
			t.Fatalf("Verify must not return ErrUnknownEntryKind under pending refound, got %v", err)
		}
		_, err = VerifyAsMember(orgID, records, &pin0, rosters, alice.userID)
		assertVerifyErr(t, err, ErrUntrustedRefound, 3)
		if errors.Is(err, ErrUnknownEntryKind) {
			t.Fatalf("VerifyAsMember must not return ErrUnknownEntryKind under pending refound, got %v", err)
		}
	})

	t.Run("pending_refound_with_trailing_refound_cannot_spoof_upgrade", func(t *testing.T) {
		aliceReset, aliceResetDev := resetTestUser(t, alice, 0x72)
		refoundRec, err := Sign(Entry{
			OrganizationID: orgID,
			Seq:            1,
			PrevHash:       pin0.Hash[:],
			Kind:           KindRefound,
			Subject:        Subject{UserID: alice.userID, Role: RoleAdmin, RosterRoot: aliceReset.root[:]},
			CreatedAt:      1700100001000,
			SignerUserID:   alice.userID,
			SignerDeviceID: aliceResetDev.id,
		}, aliceResetDev.priv)
		if err != nil {
			t.Fatalf("Sign refound: %v", err)
		}
		unknownRec := makeUnknown(2, EntryHash(refoundRec.Entry), alice.userID, aliceResetDev)
		unknownHash := EntryHash(unknownRec.Entry)
		trailingRefoundRaw, err := Encode(Entry{
			OrganizationID: orgID,
			Seq:            3,
			PrevHash:       unknownHash[:],
			Kind:           KindRefound,
			Subject:        Subject{UserID: alice.userID, Role: RoleAdmin, RosterRoot: aliceReset.root[:]},
			CreatedAt:      1700100003000,
			SignerUserID:   alice.userID,
			SignerDeviceID: aliceResetDev.id,
		})
		if err != nil {
			t.Fatalf("Encode trailing refound: %v", err)
		}
		trailingRefound := Record{Entry: trailingRefoundRaw, Signature: make([]byte, ed25519.SignatureSize)}

		records := []Record{cb.records[0], refoundRec, unknownRec, trailingRefound}
		rosters := makeRosterMap(aliceReset)

		_, err = Verify(orgID, records, &pin0, rosters)
		assertVerifyErr(t, err, ErrUntrustedRefound, 1)
		if errors.Is(err, ErrUnknownEntryKind) {
			t.Fatalf("Verify must not return ErrUnknownEntryKind when a trailing refound follows an untrusted refound, got %v", err)
		}
		_, err = VerifyAsMember(orgID, records, &pin0, rosters, "user_other")
		assertVerifyErr(t, err, ErrUntrustedRefound, 1)
		_, err = VerifyAsMember(orgID, records, &pin0, rosters, alice.userID)
		assertVerifyErr(t, err, ErrUnknownEntryKind, 2)
	})

	t.Run("genuine_unknown_kind_after_pinned_head", func(t *testing.T) {
		unknownByAlice := makeUnknown(1, pin0.Hash, alice.userID, alice.dev1)
		records := []Record{cb.records[0], unknownByAlice}
		rosters := makeRosterMap(alice)

		_, err := Verify(orgID, records, &pin0, rosters)
		assertVerifyErr(t, err, ErrUnknownEntryKind, 1)
		_, err = VerifyAsMember(orgID, records, &pin0, rosters, alice.userID)
		assertVerifyErr(t, err, ErrUnknownEntryKind, 1)

		// Replay never checks signatures, so it must not classify an unknown kind as an upgrade error.
		_, err = Replay(orgID, records)
		assertVerifyErr(t, err, ErrInvalidEntry, 1)
		if errors.Is(err, ErrUnknownEntryKind) {
			t.Fatalf("Replay must not return ErrUnknownEntryKind, got %v", err)
		}
	})

	t.Run("member_own_refound_followed_by_unknown_kind_returns_upgrade_error", func(t *testing.T) {
		aliceReset, aliceResetDev := resetTestUser(t, alice, 0x71)
		refoundRec, err := Sign(Entry{
			OrganizationID: orgID,
			Seq:            1,
			PrevHash:       pin0.Hash[:],
			Kind:           KindRefound,
			Subject:        Subject{UserID: alice.userID, Role: RoleAdmin, RosterRoot: aliceReset.root[:]},
			CreatedAt:      1700100001000,
			SignerUserID:   alice.userID,
			SignerDeviceID: aliceResetDev.id,
		}, aliceResetDev.priv)
		if err != nil {
			t.Fatalf("Sign alice refound: %v", err)
		}
		unknownByAlice := makeUnknown(2, EntryHash(refoundRec.Entry), alice.userID, aliceResetDev)
		records := []Record{cb.records[0], refoundRec, unknownByAlice}
		rosters := makeRosterMap(aliceReset)

		// Alice trusts her own refound, so a validly signed unknown kind after it surfaces ErrUnknownEntryKind.
		_, err = VerifyAsMember(orgID, records, &pin0, rosters, alice.userID)
		assertVerifyErr(t, err, ErrUnknownEntryKind, 2)

		// Another member and unattributed Verify still treat the refound as untrusted.
		_, err = Verify(orgID, records, &pin0, rosters)
		assertVerifyErr(t, err, ErrUntrustedRefound, 1)
		_, err = VerifyAsMember(orgID, records, &pin0, rosters, "user_other")
		assertVerifyErr(t, err, ErrUntrustedRefound, 1)

		// A forged unknown kind after alice's own refound must fail signature verification, not ErrUnknownEntryKind.
		forged := Record{Entry: unknownByAlice.Entry, Signature: make([]byte, ed25519.SignatureSize)}
		_, err = VerifyAsMember(orgID, []Record{cb.records[0], refoundRec, forged}, &pin0, rosters, alice.userID)
		assertVerifyErr(t, err, ErrBadSignature, 2)
	})

	t.Run("saved_pin_at_or_past_unknown_kind_returns_upgrade_error", func(t *testing.T) {
		unknownByAlice := makeUnknown(1, pin0.Hash, alice.userID, alice.dev1)
		unknownHash := EntryHash(unknownByAlice.Entry)
		bob := makeTestUser(t, "user_bob_pinned_unknown", 0x72, 0, false)
		laterAdd, err := Sign(Entry{
			OrganizationID: orgID,
			Seq:            2,
			PrevHash:       unknownHash[:],
			Kind:           KindAddMember,
			Subject:        Subject{UserID: bob.userID, Role: RoleMember, RosterRoot: bob.root[:]},
			CreatedAt:      1700100002000,
			SignerUserID:   alice.userID,
			SignerDeviceID: alice.dev1.id,
		}, alice.dev1.priv)
		if err != nil {
			t.Fatalf("Sign laterAdd: %v", err)
		}
		records := []Record{cb.records[0], unknownByAlice, laterAdd}
		pinAtUnknown := Head{Seq: 1, Hash: unknownHash}
		pinPastUnknown := Head{Seq: 2, Hash: EntryHash(laterAdd.Entry)}
		rosters := makeRosterMap(alice, bob)

		_, err = Verify(orgID, records[:2], &pinAtUnknown, rosters)
		assertVerifyErr(t, err, ErrUnknownEntryKind, 1)
		_, err = Verify(orgID, records, &pinPastUnknown, rosters)
		assertVerifyErr(t, err, ErrUnknownEntryKind, 1)

		// A forked pin that does not match records[:pinned.Seq+1] must still fail as ErrFork.
		wrongPin := Head{Seq: 2, Hash: pin0.Hash}
		_, err = Verify(orgID, records, &wrongPin, rosters)
		assertVerifyErr(t, err, ErrFork, 2)
	})
}

func TestOrgRosterUntrustedUnknownKindNeverLeaksSpoofedUpgradeText(t *testing.T) {
	const orgID = "org_spoof_kind"
	alice := makeTestUser(t, "user_alice", 0x75, 0, false)
	spoofKind := ErrUnknownEntryKind.Error() + `: unknown kind "x"`

	var seq0Raw, seq1Raw, createdRaw [8]byte
	binary.BigEndian.PutUint64(seq1Raw[:], 1)
	binary.BigEndian.PutUint64(createdRaw[:], 1700100020000)

	seq0Bytes := buildRawFields(
		[]byte{EntryVersion}, []byte(orgID), seq0Raw[:], nil,
		[]byte(spoofKind), []byte(alice.userID), []byte(RoleAdmin), alice.root[:],
		createdRaw[:], []byte(alice.userID), []byte(alice.dev1.id),
	)
	_, err := Verify(orgID, []Record{{Entry: seq0Bytes, Signature: make([]byte, ed25519.SignatureSize)}}, nil, makeRosterMap(alice))
	assertVerifyErr(t, err, ErrInvalidFound, 0)
	if strings.Contains(err.Error(), ErrUnknownEntryKind.Error()) || strings.Contains(err.Error(), "unknown kind") {
		t.Fatalf("ErrInvalidFound %q leaked spoofed kind", err.Error())
	}

	state := newVerifyState(1)
	state.active[alice.userID] = Member{UserID: alice.userID, Role: RoleAdmin, RosterRoot: alice.root}
	err = state.apply(
		Entry{Seq: 1, Kind: EntryKind(spoofKind), SignerUserID: alice.userID, SignerDeviceID: alice.dev1.id},
		Record{},
		makeRosterMap(alice),
		applyReplayOnly,
	)
	assertVerifyErr(t, err, ErrInvalidEntry, 1)
	if strings.Contains(err.Error(), ErrUnknownEntryKind.Error()) || strings.Contains(err.Error(), `: unknown kind "`) {
		t.Fatalf("applyReplayOnly %q leaked spoofed kind", err.Error())
	}

	badUTF8 := buildRawFields(
		[]byte{EntryVersion}, []byte(orgID), seq1Raw[:], alice.root[:],
		[]byte{0xff, 0xfe}, []byte(alice.userID), []byte(RoleAdmin), nil,
		createdRaw[:], []byte(alice.userID), []byte(alice.dev1.id),
	)
	if _, err := Decode(badUTF8); !errors.Is(err, ErrInvalidEntry) {
		t.Fatalf("Decode(bad UTF-8 kind) err = %v, want ErrInvalidEntry", err)
	}
}
