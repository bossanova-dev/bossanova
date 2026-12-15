package orgroster

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"reflect"
	"testing"

	"github.com/recurser/bossalib/contract/cloud/deviceroster"
)

var updateVectors = flag.Bool("update", false, "regenerate orgroster interoperability vectors")

type recordVector struct {
	Entry     string `json:"entry"`
	Signature string `json:"signature"`
}

type headVector struct {
	Seq  uint64 `json:"seq"`
	Hash string `json:"hash"`
}

type userRosterVector struct {
	Name       string         `json:"name"`
	UserScope  string         `json:"userScope"`
	RosterRoot string         `json:"rosterRoot"`
	Records    []recordVector `json:"records"`
	// Pinned is the head the user roster is verified at; absent means its
	// genesis. A roster carrying a reset is pinned at it, so the reset is trusted.
	Pinned *headVector `json:"pinned,omitempty"`
}

type subjectVector struct {
	UserID     string `json:"userID"`
	Role       Role   `json:"role"`
	RosterRoot string `json:"rosterRoot"`
}

type entryFieldsVector struct {
	Version        uint8         `json:"version"`
	OrganizationID string        `json:"organizationID"`
	Seq            uint64        `json:"seq"`
	PrevHash       string        `json:"prevHash"`
	Kind           EntryKind     `json:"kind"`
	Subject        subjectVector `json:"subject"`
	CreatedAt      uint64        `json:"createdAt"`
	SignerUserID   string        `json:"signerUserID"`
	SignerDeviceID string        `json:"signerDeviceID"`
}

type entryVector struct {
	Name       string            `json:"name"`
	Entry      entryFieldsVector `json:"entry"`
	SignerSeed string            `json:"signerSeed"`
	Canonical  string            `json:"canonical"`
	EntryHash  string            `json:"entryHash"`
	Signature  string            `json:"signature"`
}

type expectedMemberVector struct {
	UserID     string `json:"userID"`
	Role       Role   `json:"role"`
	RosterRoot string `json:"rosterRoot"`
}

type verifyCaseVector struct {
	Name            string                 `json:"name"`
	OrganizationID  string                 `json:"organizationID"`
	UserRosterSet   string                 `json:"userRosterSet"`
	Records         []recordVector         `json:"records"`
	Pinned          *headVector            `json:"pinned,omitempty"`
	ExpectValid     bool                   `json:"expectValid"`
	ExpectError     string                 `json:"expectError,omitempty"`
	ExpectSeq       *uint64                `json:"expectSeq,omitempty"`
	ExpectedHead    *headVector            `json:"expectedHead,omitempty"`
	ExpectedMembers []expectedMemberVector `json:"expectedMembers,omitempty"`
	// ExpectPendingRefound marks a valid chain whose refound is past the pin:
	// plain verification projects no members, and verifying as MemberUserID,
	// who signed the refound, trusts it and projects ExpectedMembers.
	ExpectPendingRefound bool   `json:"expectPendingRefound,omitempty"`
	MemberUserID         string `json:"memberUserID,omitempty"`
}

type vectorFile struct {
	Version        int                 `json:"version"`
	Encoding       string              `json:"encoding"`
	UserRosters    []userRosterVector  `json:"userRosters"`
	UserRosterSets map[string][]string `json:"userRosterSets"`
	Entries        []entryVector       `json:"entries"`
	VerifyCases    []verifyCaseVector  `json:"verifyCases"`
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	if s == "" {
		return nil
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("hex decode %q: %v", s, err)
	}
	return b
}

func TestOrgRosterVectors(t *testing.T) {
	const path = "testdata/vectors.json"
	if *updateVectors {
		v := generateOrgVectors(t)
		data, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			t.Fatalf("marshal vectors: %v", err)
		}
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatalf("mkdir testdata: %v", err)
		}
		if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
			t.Fatalf("write vectors: %v", err)
		}
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var v vectorFile
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	if v.Version != 1 {
		t.Fatalf("unsupported vector version %d", v.Version)
	}
	if want := generateOrgVectors(t); !reflect.DeepEqual(v, want) {
		t.Fatalf("checked-in %s drifted from deterministic generator; run with -update", path)
	}

	verifiedUserRosters := verifyUserRosterVectors(t, v)
	verifyOrgEntryVectors(t, v)
	verifyOrgChainCaseVectors(t, v, verifiedUserRosters)
}

type verifiedUserRoster struct {
	userScope string
	root      [32]byte
	roster    *deviceroster.Roster
}

func verifyUserRosterVectors(t *testing.T, v vectorFile) map[string]verifiedUserRoster {
	t.Helper()
	out := make(map[string]verifiedUserRoster, len(v.UserRosters))
	for _, ur := range v.UserRosters {
		var root [32]byte
		copy(root[:], mustHex(t, ur.RosterRoot))
		recs := make([]deviceroster.Record, 0, len(ur.Records))
		for _, rv := range ur.Records {
			recs = append(recs, deviceroster.Record{
				Entry:     mustHex(t, rv.Entry),
				Signature: mustHex(t, rv.Signature),
			})
		}
		pin := &deviceroster.Head{Seq: 0, Hash: root}
		if ur.Pinned != nil {
			pin = &deviceroster.Head{Seq: ur.Pinned.Seq}
			copy(pin.Hash[:], mustHex(t, ur.Pinned.Hash))
		}
		dr, err := deviceroster.Verify(ur.UserScope, recs, pin)
		if err != nil {
			t.Fatalf("userRoster[%s] deviceroster.Verify: %v", ur.Name, err)
		}
		out[ur.Name] = verifiedUserRoster{userScope: ur.UserScope, root: root, roster: dr}
	}
	return out
}

func verifyOrgEntryVectors(t *testing.T, v vectorFile) {
	t.Helper()
	for _, tc := range v.Entries {
		entry := Entry{
			Version:        tc.Entry.Version,
			OrganizationID: tc.Entry.OrganizationID,
			Seq:            tc.Entry.Seq,
			PrevHash:       mustHex(t, tc.Entry.PrevHash),
			Kind:           tc.Entry.Kind,
			Subject: Subject{
				UserID:     tc.Entry.Subject.UserID,
				Role:       tc.Entry.Subject.Role,
				RosterRoot: mustHex(t, tc.Entry.Subject.RosterRoot),
			},
			CreatedAt:      tc.Entry.CreatedAt,
			SignerUserID:   tc.Entry.SignerUserID,
			SignerDeviceID: tc.Entry.SignerDeviceID,
		}
		raw, err := Encode(entry)
		if err != nil {
			t.Fatalf("entry[%s] Encode: %v", tc.Name, err)
		}
		if hex.EncodeToString(raw) != tc.Canonical {
			t.Fatalf("entry[%s] canonical mismatch", tc.Name)
		}
		decoded, err := Decode(raw)
		if err != nil || !reflect.DeepEqual(decoded, entry) {
			t.Fatalf("entry[%s] Decode = (%+v, %v), want %+v", tc.Name, decoded, err, entry)
		}
		sum := EntryHash(raw)
		if hex.EncodeToString(sum[:]) != tc.EntryHash {
			t.Fatalf("entry[%s] entryHash mismatch", tc.Name)
		}
		key := ed25519.NewKeyFromSeed(mustHex(t, tc.SignerSeed))
		rec, err := Sign(entry, key)
		if err != nil || hex.EncodeToString(rec.Signature) != tc.Signature {
			t.Fatalf("entry[%s] Sign mismatch: err=%v", tc.Name, err)
		}
	}
}

func verifyOrgChainCaseVectors(t *testing.T, v vectorFile, byName map[string]verifiedUserRoster) {
	t.Helper()
	errByCode := map[string]error{
		"empty_chain":           ErrEmptyChain,
		"invalid_entry":         ErrInvalidEntry,
		"wrong_organization":    ErrWrongOrganization,
		"bad_sequence":          ErrBadSequence,
		"bad_prev_hash":         ErrBadPrevHash,
		"bad_signature":         ErrBadSignature,
		"invalid_found":         ErrInvalidFound,
		"unauthorized_signer":   ErrUnauthorizedSigner,
		"signer_not_admin":      ErrSignerNotAdmin,
		"signer_removed":        ErrSignerRemoved,
		"signer_device_revoked": ErrSignerDeviceRevoked,
		"roster_unavailable":    ErrRosterUnavailable,
		"member_already_exists": ErrMemberAlreadyExists,
		"member_not_found":      ErrMemberNotFound,
		"last_admin":            ErrLastAdmin,
		"rollback":              ErrRollback,
		"fork":                  ErrFork,
		"invalid_refound":       ErrInvalidRefound,
	}

	for _, tc := range v.VerifyCases {
		t.Run(tc.Name, func(t *testing.T) {
			records := make([]Record, 0, len(tc.Records))
			for _, rv := range tc.Records {
				records = append(records, Record{
					Entry:     mustHex(t, rv.Entry),
					Signature: mustHex(t, rv.Signature),
				})
			}
			var pinned *Head
			if tc.Pinned != nil {
				var h [32]byte
				copy(h[:], mustHex(t, tc.Pinned.Hash))
				pinned = &Head{Seq: tc.Pinned.Seq, Hash: h}
			}
			rosters := buildVectorResolver(t, v.UserRosterSets[tc.UserRosterSet], byName)

			roster, err := Verify(tc.OrganizationID, records, pinned, rosters)
			if tc.ExpectValid && tc.ExpectPendingRefound {
				if _, pending := roster.PendingRefound(); err != nil || !pending || len(roster.Members()) != 0 {
					t.Fatalf("Verify(%s) = (%v, %v), want a pending refound and no members", tc.Name, roster, err)
				}
				roster, err = VerifyAsMember(tc.OrganizationID, records, pinned, rosters, tc.MemberUserID)
			}
			if tc.ExpectValid {
				if err != nil {
					t.Fatalf("Verify(%s) unexpected error: %v", tc.Name, err)
				}
				assertExpectedOrgRoster(t, roster, tc)
				return
			}
			wantErr, ok := errByCode[tc.ExpectError]
			if !ok {
				t.Fatalf("unknown expectError code %q", tc.ExpectError)
			}
			if tc.ExpectSeq == nil {
				t.Fatalf("case %s missing expectSeq", tc.Name)
			}
			assertVerifyErr(t, err, wantErr, *tc.ExpectSeq)
		})
	}
}

func buildVectorResolver(t *testing.T, names []string, byName map[string]verifiedUserRoster) UserRosters {
	t.Helper()
	index := make(map[rosterKey]*deviceroster.Roster, len(names))
	for _, name := range names {
		ur, ok := byName[name]
		if !ok {
			t.Fatalf("unknown userRoster %q in set", name)
		}
		index[rosterKey{userID: ur.userScope, root: ur.root}] = ur.roster
	}
	return UserRostersFunc(func(userID string, root [32]byte) (*deviceroster.Roster, error) {
		r, ok := index[rosterKey{userID: userID, root: root}]
		if !ok {
			return nil, fmt.Errorf("roster not found for %s", userID)
		}
		return r, nil
	})
}

func assertExpectedOrgRoster(t *testing.T, roster *Roster, tc verifyCaseVector) {
	t.Helper()
	if roster.OrganizationID() != tc.OrganizationID {
		t.Fatalf("OrganizationID = %q, want %q", roster.OrganizationID(), tc.OrganizationID)
	}
	if tc.ExpectedHead != nil {
		gotHead := roster.Head()
		if gotHead.Seq != tc.ExpectedHead.Seq || hex.EncodeToString(gotHead.Hash[:]) != tc.ExpectedHead.Hash {
			t.Fatalf("head = (%d, %x), want (%d, %s)", gotHead.Seq, gotHead.Hash, tc.ExpectedHead.Seq, tc.ExpectedHead.Hash)
		}
	}
	gotMembers := roster.Members()
	if len(gotMembers) != len(tc.ExpectedMembers) {
		t.Fatalf("len(Members) = %d, want %d", len(gotMembers), len(tc.ExpectedMembers))
	}
	for i, want := range tc.ExpectedMembers {
		got := gotMembers[i]
		if got.UserID != want.UserID || got.Role != want.Role || hex.EncodeToString(got.RosterRoot[:]) != want.RosterRoot {
			t.Fatalf("Members[%d] = (%s, %s, %x), want (%s, %s, %s)", i, got.UserID, got.Role, got.RosterRoot, want.UserID, want.Role, want.RosterRoot)
		}
		role, root, ok := roster.Role(want.UserID)
		if !ok || role != want.Role || hex.EncodeToString(root[:]) != want.RosterRoot {
			t.Fatalf("Role(%s) = (%s, %x, %v), want (%s, %s, true)", want.UserID, role, root, ok, want.Role, want.RosterRoot)
		}
	}
}

func seqPtr(s uint64) *uint64 { return &s }

func toOrgRecordVectors(recs []Record) []recordVector {
	out := make([]recordVector, 0, len(recs))
	for _, r := range recs {
		out = append(out, recordVector{Entry: hex.EncodeToString(r.Entry), Signature: hex.EncodeToString(r.Signature)})
	}
	return out
}

func toDRRecordVectors(recs []deviceroster.Record) []recordVector {
	out := make([]recordVector, 0, len(recs))
	for _, r := range recs {
		out = append(out, recordVector{Entry: hex.EncodeToString(r.Entry), Signature: hex.EncodeToString(r.Signature)})
	}
	return out
}

func generateOrgVectors(t *testing.T) vectorFile {
	t.Helper()
	h := hex.EncodeToString

	aliceInit := makeTestUser(t, "user_alice", 0x11, 0x12, false)
	aliceRev := makeTestUser(t, "user_alice", 0x11, 0x12, true)
	bob := makeTestUser(t, "user_bob", 0x21, 0, false)
	carol := makeTestUser(t, "user_carol", 0x31, 0, false)
	dave := makeTestUser(t, "user_dave", 0x41, 0, false)
	mallory := makeTestUser(t, "user_mallory", 0x91, 0, false)

	const orgID = "org_vec_01"
	type builtEntry struct {
		name  string
		entry Entry
		seed  []byte
		rec   Record
		hash  [32]byte
	}
	var built []builtEntry
	addEntry := func(name string, e Entry, dev testDevice) {
		e.Version = EntryVersion
		e.OrganizationID = orgID
		if len(built) > 0 {
			prev := built[len(built)-1]
			e.Seq = prev.entry.Seq + 1
			e.PrevHash = prev.hash[:]
		}
		rec, err := Sign(e, dev.priv)
		if err != nil {
			t.Fatalf("Sign %s: %v", name, err)
		}
		built = append(built, builtEntry{name: name, entry: e, seed: dev.seed, rec: rec, hash: EntryHash(rec.Entry)})
	}

	addEntry("found_alice", Entry{
		Kind:           KindFound,
		Subject:        Subject{UserID: aliceInit.userID, Role: RoleAdmin, RosterRoot: aliceInit.root[:]},
		CreatedAt:      1700100000000,
		SignerUserID:   aliceInit.userID,
		SignerDeviceID: aliceInit.dev1.id,
	}, aliceInit.dev1)
	addEntry("add_bob_admin", Entry{
		Kind:           KindAddMember,
		Subject:        Subject{UserID: bob.userID, Role: RoleAdmin, RosterRoot: bob.root[:]},
		CreatedAt:      1700100001000,
		SignerUserID:   aliceInit.userID,
		SignerDeviceID: aliceInit.dev1.id,
	}, aliceInit.dev1)
	addEntry("add_carol_member", Entry{
		Kind:           KindAddMember,
		Subject:        Subject{UserID: carol.userID, Role: RoleMember, RosterRoot: carol.root[:]},
		CreatedAt:      1700100002000,
		SignerUserID:   bob.userID,
		SignerDeviceID: bob.dev1.id,
	}, bob.dev1)
	addEntry("set_role_promote_carol", Entry{
		Kind:           KindSetRole,
		Subject:        Subject{UserID: carol.userID, Role: RoleAdmin},
		CreatedAt:      1700100003000,
		SignerUserID:   bob.userID,
		SignerDeviceID: bob.dev1.id,
	}, bob.dev1)
	addEntry("set_role_demote_carol", Entry{
		Kind:           KindSetRole,
		Subject:        Subject{UserID: carol.userID, Role: RoleMember},
		CreatedAt:      1700100004000,
		SignerUserID:   aliceInit.userID,
		SignerDeviceID: aliceInit.dev2.id,
	}, aliceInit.dev2)
	addEntry("remove_carol", Entry{
		Kind:           KindRemoveMember,
		Subject:        Subject{UserID: carol.userID},
		CreatedAt:      1700100005000,
		SignerUserID:   bob.userID,
		SignerDeviceID: bob.dev1.id,
	}, bob.dev1)
	addEntry("readd_carol_member", Entry{
		Kind:           KindAddMember,
		Subject:        Subject{UserID: carol.userID, Role: RoleMember, RosterRoot: carol.root[:]},
		CreatedAt:      1700100006000,
		SignerUserID:   bob.userID,
		SignerDeviceID: bob.dev1.id,
	}, bob.dev1)

	entryVectors := make([]entryVector, 0, len(built))
	fullRecords := make([]Record, 0, len(built))
	for _, be := range built {
		fullRecords = append(fullRecords, be.rec)
		entryVectors = append(entryVectors, entryVector{
			Name: be.name,
			Entry: entryFieldsVector{
				Version:        be.entry.Version,
				OrganizationID: be.entry.OrganizationID,
				Seq:            be.entry.Seq,
				PrevHash:       h(be.entry.PrevHash),
				Kind:           be.entry.Kind,
				Subject: subjectVector{
					UserID:     be.entry.Subject.UserID,
					Role:       be.entry.Subject.Role,
					RosterRoot: h(be.entry.Subject.RosterRoot),
				},
				CreatedAt:      be.entry.CreatedAt,
				SignerUserID:   be.entry.SignerUserID,
				SignerDeviceID: be.entry.SignerDeviceID,
			},
			SignerSeed: h(be.seed),
			Canonical:  h(be.rec.Entry),
			EntryHash:  h(be.hash[:]),
			Signature:  h(be.rec.Signature),
		})
	}

	mustSign := func(e Entry, priv ed25519.PrivateKey) Record {
		e.Version = EntryVersion
		e.OrganizationID = orgID
		rec, err := Sign(e, priv)
		if err != nil {
			t.Fatalf("Sign auxiliary: %v", err)
		}
		return rec
	}

	injectedRec := mustSign(Entry{
		Seq:            1,
		PrevHash:       built[0].hash[:],
		Kind:           KindAddMember,
		Subject:        Subject{UserID: dave.userID, Role: RoleMember, RosterRoot: dave.root[:]},
		CreatedAt:      1700100001000,
		SignerUserID:   mallory.userID,
		SignerDeviceID: mallory.dev1.id,
	}, mallory.dev1.priv)

	alteredEntry := append([]byte(nil), built[1].rec.Entry...)
	bobPos := bytes.Index(alteredEntry, []byte("user_bob"))
	alteredEntry[bobPos+len("user_bob")-1] = 'c'

	nonAdminRec := mustSign(Entry{
		Seq:            3,
		PrevHash:       built[2].hash[:],
		Kind:           KindAddMember,
		Subject:        Subject{UserID: dave.userID, Role: RoleMember, RosterRoot: dave.root[:]},
		CreatedAt:      1700100003000,
		SignerUserID:   carol.userID,
		SignerDeviceID: carol.dev1.id,
	}, carol.dev1.priv)

	removeAliceRec := mustSign(Entry{
		Seq:            2,
		PrevHash:       built[1].hash[:],
		Kind:           KindRemoveMember,
		Subject:        Subject{UserID: aliceInit.userID},
		CreatedAt:      1700100002000,
		SignerUserID:   bob.userID,
		SignerDeviceID: bob.dev1.id,
	}, bob.dev1.priv)
	removeAliceHash := EntryHash(removeAliceRec.Entry)
	removedAdminRec := mustSign(Entry{
		Seq:            3,
		PrevHash:       removeAliceHash[:],
		Kind:           KindAddMember,
		Subject:        Subject{UserID: dave.userID, Role: RoleMember, RosterRoot: dave.root[:]},
		CreatedAt:      1700100003000,
		SignerUserID:   aliceInit.userID,
		SignerDeviceID: aliceInit.dev2.id,
	}, aliceInit.dev2.priv)

	revokedDeviceRec := mustSign(Entry{
		Seq:            2,
		PrevHash:       built[1].hash[:],
		Kind:           KindAddMember,
		Subject:        Subject{UserID: dave.userID, Role: RoleMember, RosterRoot: dave.root[:]},
		CreatedAt:      1700100002000,
		SignerUserID:   aliceInit.userID,
		SignerDeviceID: aliceInit.dev1.id,
	}, aliceInit.dev1.priv)

	lastAdminRemRec := mustSign(Entry{
		Seq:            1,
		PrevHash:       built[0].hash[:],
		Kind:           KindRemoveMember,
		Subject:        Subject{UserID: aliceInit.userID},
		CreatedAt:      1700100001000,
		SignerUserID:   aliceInit.userID,
		SignerDeviceID: aliceInit.dev1.id,
	}, aliceInit.dev1.priv)

	lastAdminDemoteRec := mustSign(Entry{
		Seq:            1,
		PrevHash:       built[0].hash[:],
		Kind:           KindSetRole,
		Subject:        Subject{UserID: aliceInit.userID, Role: RoleMember},
		CreatedAt:      1700100001000,
		SignerUserID:   aliceInit.userID,
		SignerDeviceID: aliceInit.dev1.id,
	}, aliceInit.dev1.priv)

	forkRec := mustSign(Entry{
		Seq:            1,
		PrevHash:       built[0].hash[:],
		Kind:           KindAddMember,
		Subject:        Subject{UserID: dave.userID, Role: RoleMember, RosterRoot: dave.root[:]},
		CreatedAt:      1700100001500,
		SignerUserID:   aliceInit.userID,
		SignerDeviceID: aliceInit.dev1.id,
	}, aliceInit.dev1.priv)

	wrongBobRoot := bob.root
	wrongBobRoot[0] ^= 0xff
	addBobWrongRoot := mustSign(Entry{
		Seq:            1,
		PrevHash:       built[0].hash[:],
		Kind:           KindAddMember,
		Subject:        Subject{UserID: bob.userID, Role: RoleAdmin, RosterRoot: wrongBobRoot[:]},
		CreatedAt:      1700100001000,
		SignerUserID:   aliceInit.userID,
		SignerDeviceID: aliceInit.dev1.id,
	}, aliceInit.dev1.priv)
	addBobWrongRootHash := EntryHash(addBobWrongRoot.Entry)
	bobWithWrongRootSigns := mustSign(Entry{
		Seq:            2,
		PrevHash:       addBobWrongRootHash[:],
		Kind:           KindAddMember,
		Subject:        Subject{UserID: dave.userID, Role: RoleMember, RosterRoot: dave.root[:]},
		CreatedAt:      1700100002000,
		SignerUserID:   bob.userID,
		SignerDeviceID: bob.dev1.id,
	}, bob.dev1.priv)

	expectedFullMembers := []expectedMemberVector{
		{UserID: aliceInit.userID, Role: RoleAdmin, RosterRoot: h(aliceInit.root[:])},
		{UserID: bob.userID, Role: RoleAdmin, RosterRoot: h(bob.root[:])},
		{UserID: carol.userID, Role: RoleMember, RosterRoot: h(carol.root[:])},
	}

	verifyCases := []verifyCaseVector{
		{
			Name:            "valid_full_lifecycle",
			OrganizationID:  orgID,
			UserRosterSet:   "current",
			Records:         toOrgRecordVectors(fullRecords),
			Pinned:          &headVector{Seq: 1, Hash: h(built[1].hash[:])},
			ExpectValid:     true,
			ExpectedHead:    &headVector{Seq: 6, Hash: h(built[6].hash[:])},
			ExpectedMembers: expectedFullMembers,
		},
		{
			Name:            "valid_unpinned_full_chain",
			OrganizationID:  orgID,
			UserRosterSet:   "initial",
			Records:         toOrgRecordVectors(fullRecords),
			ExpectValid:     true,
			ExpectedHead:    &headVector{Seq: 6, Hash: h(built[6].hash[:])},
			ExpectedMembers: expectedFullMembers,
		},
		{
			Name:           "reject_injected_entry",
			OrganizationID: orgID,
			UserRosterSet:  "initial",
			Records:        toOrgRecordVectors([]Record{built[0].rec, injectedRec}),
			ExpectValid:    false,
			ExpectError:    "unauthorized_signer",
			ExpectSeq:      seqPtr(1),
		},
		{
			Name:           "reject_altered_byte",
			OrganizationID: orgID,
			UserRosterSet:  "initial",
			Records:        toOrgRecordVectors([]Record{built[0].rec, {Entry: alteredEntry, Signature: built[1].rec.Signature}}),
			ExpectValid:    false,
			ExpectError:    "bad_signature",
			ExpectSeq:      seqPtr(1),
		},
		{
			Name:           "reject_reordered_pair",
			OrganizationID: orgID,
			UserRosterSet:  "initial",
			Records:        toOrgRecordVectors([]Record{built[0].rec, built[2].rec, built[1].rec}),
			ExpectValid:    false,
			ExpectError:    "bad_sequence",
			ExpectSeq:      seqPtr(1),
		},
		{
			Name:           "reject_non_admin_signer",
			OrganizationID: orgID,
			UserRosterSet:  "initial",
			Records:        toOrgRecordVectors([]Record{built[0].rec, built[1].rec, built[2].rec, nonAdminRec}),
			ExpectValid:    false,
			ExpectError:    "signer_not_admin",
			ExpectSeq:      seqPtr(3),
		},
		{
			Name:           "reject_removed_admin_signer",
			OrganizationID: orgID,
			UserRosterSet:  "initial",
			Records:        toOrgRecordVectors([]Record{built[0].rec, built[1].rec, removeAliceRec, removedAdminRec}),
			ExpectValid:    false,
			ExpectError:    "signer_removed",
			ExpectSeq:      seqPtr(3),
		},
		{
			Name:           "reject_revoked_device_signer",
			OrganizationID: orgID,
			UserRosterSet:  "current",
			Records:        toOrgRecordVectors([]Record{built[0].rec, built[1].rec, revokedDeviceRec}),
			Pinned:         &headVector{Seq: 1, Hash: h(built[1].hash[:])},
			ExpectValid:    false,
			ExpectError:    "signer_device_revoked",
			ExpectSeq:      seqPtr(2),
		},
		{
			Name:           "reject_last_admin_removal",
			OrganizationID: orgID,
			UserRosterSet:  "initial",
			Records:        toOrgRecordVectors([]Record{built[0].rec, lastAdminRemRec}),
			ExpectValid:    false,
			ExpectError:    "last_admin",
			ExpectSeq:      seqPtr(1),
		},
		{
			Name:           "reject_last_admin_demotion",
			OrganizationID: orgID,
			UserRosterSet:  "initial",
			Records:        toOrgRecordVectors([]Record{built[0].rec, lastAdminDemoteRec}),
			ExpectValid:    false,
			ExpectError:    "last_admin",
			ExpectSeq:      seqPtr(1),
		},
		{
			Name:           "reject_rollback_below_head",
			OrganizationID: orgID,
			UserRosterSet:  "initial",
			Records:        toOrgRecordVectors([]Record{built[0].rec}),
			Pinned:         &headVector{Seq: 1, Hash: h(built[1].hash[:])},
			ExpectValid:    false,
			ExpectError:    "rollback",
			ExpectSeq:      seqPtr(1),
		},
		{
			Name:           "reject_fork_at_head",
			OrganizationID: orgID,
			UserRosterSet:  "initial",
			Records:        toOrgRecordVectors([]Record{built[0].rec, forkRec}),
			Pinned:         &headVector{Seq: 1, Hash: h(built[1].hash[:])},
			ExpectValid:    false,
			ExpectError:    "fork",
			ExpectSeq:      seqPtr(1),
		},
		{
			Name:           "reject_wrong_organization",
			OrganizationID: "org_vec_other",
			UserRosterSet:  "initial",
			Records:        toOrgRecordVectors([]Record{built[0].rec, built[1].rec}),
			ExpectValid:    false,
			ExpectError:    "wrong_organization",
			ExpectSeq:      seqPtr(0),
		},
		{
			Name:           "reject_wrong_roster_root",
			OrganizationID: orgID,
			UserRosterSet:  "initial",
			Records:        toOrgRecordVectors([]Record{built[0].rec, addBobWrongRoot, bobWithWrongRootSigns}),
			ExpectValid:    false,
			ExpectError:    "roster_unavailable",
			ExpectSeq:      seqPtr(2),
		},
	}

	refoundUsers, refoundCases := generateRefoundVectors(t, aliceInit, bob)
	verifyCases = append(verifyCases, refoundCases...)

	return vectorFile{
		Version:  1,
		Encoding: "All byte fields are lowercase hex. Lengths are uint32 big-endian; seq and createdAt are uint64 big-endian. Domains terminate with NUL (0x00).",
		UserRosters: []userRosterVector{
			{Name: "alice_initial", UserScope: aliceInit.userID, RosterRoot: h(aliceInit.root[:]), Records: toDRRecordVectors(aliceInit.records)},
			{Name: "alice_dev1_revoked", UserScope: aliceRev.userID, RosterRoot: h(aliceRev.root[:]), Records: toDRRecordVectors(aliceRev.records)},
			{Name: "bob", UserScope: bob.userID, RosterRoot: h(bob.root[:]), Records: toDRRecordVectors(bob.records)},
			{Name: "carol", UserScope: carol.userID, RosterRoot: h(carol.root[:]), Records: toDRRecordVectors(carol.records)},
			{Name: "dave", UserScope: dave.userID, RosterRoot: h(dave.root[:]), Records: toDRRecordVectors(dave.records)},
			{Name: "mallory", UserScope: mallory.userID, RosterRoot: h(mallory.root[:]), Records: toDRRecordVectors(mallory.records)},
			refoundUsers,
		},
		UserRosterSets: map[string][]string{
			"initial": {"alice_initial", "bob", "carol", "dave", "mallory"},
			"current": {"alice_dev1_revoked", "bob", "carol", "dave", "mallory"},
			"reset":   {"alice_reset", "bob"},
		},
		Entries:     entryVectors,
		VerifyCases: verifyCases,
	}
}

// generateRefoundVectors covers the refound of a sole owner's organization
// after their device-roster reset, and the refusals around it.
func generateRefoundVectors(t *testing.T, alice, bob testUser) (userRosterVector, []verifyCaseVector) {
	t.Helper()
	h := hex.EncodeToString
	const orgID = "org_vec_sole"
	aliceReset, resetDev := resetTestUser(t, alice, 0x13)
	resetHead := aliceReset.roster.Head()
	sign := func(seq uint64, prev []byte, kind EntryKind, subject Subject, dev testDevice) Record {
		rec, err := Sign(Entry{
			Version: EntryVersion, OrganizationID: orgID, Seq: seq, PrevHash: prev, Kind: kind, Subject: subject,
			CreatedAt: 1700200000000 + seq*1000, SignerUserID: alice.userID, SignerDeviceID: dev.id,
		}, dev.priv)
		if err != nil {
			t.Fatalf("Sign %s: %v", kind, err)
		}
		return rec
	}
	aliceAdmin := Subject{UserID: alice.userID, Role: RoleAdmin, RosterRoot: alice.root[:]}
	found := sign(0, nil, KindFound, aliceAdmin, alice.dev1)
	foundHash := EntryHash(found.Entry)
	refound := sign(1, foundHash[:], KindRefound, aliceAdmin, resetDev)
	refoundHash := EntryHash(refound.Entry)
	addBob := sign(1, foundHash[:], KindAddMember, Subject{UserID: bob.userID, Role: RoleMember, RosterRoot: bob.root[:]}, alice.dev1)
	addBobHash := EntryHash(addBob.Entry)
	sharedRefound := sign(2, addBobHash[:], KindRefound, aliceAdmin, resetDev)
	members := []expectedMemberVector{{UserID: alice.userID, Role: RoleAdmin, RosterRoot: h(alice.root[:])}}

	user := userRosterVector{
		Name: "alice_reset", UserScope: alice.userID, RosterRoot: h(alice.root[:]),
		Records: toDRRecordVectors(aliceReset.records),
		Pinned:  &headVector{Seq: resetHead.Seq, Hash: h(resetHead.Hash[:])},
	}
	return user, []verifyCaseVector{
		{
			Name: "valid_refound_after_reset", OrganizationID: orgID, UserRosterSet: "reset",
			Records: toOrgRecordVectors([]Record{found, refound}), ExpectValid: true,
			ExpectedHead: &headVector{Seq: 1, Hash: h(refoundHash[:])}, ExpectedMembers: members,
		},
		{
			Name: "valid_refound_pending_past_pin", OrganizationID: orgID, UserRosterSet: "reset",
			Records: toOrgRecordVectors([]Record{found, refound}),
			Pinned:  &headVector{Seq: 0, Hash: h(foundHash[:])}, ExpectValid: true,
			ExpectedHead: &headVector{Seq: 1, Hash: h(refoundHash[:])}, ExpectedMembers: members,
			ExpectPendingRefound: true, MemberUserID: alice.userID,
		},
		{
			Name: "reject_refound_shared_organization", OrganizationID: orgID, UserRosterSet: "reset",
			Records:     toOrgRecordVectors([]Record{found, addBob, sharedRefound}),
			ExpectError: "invalid_refound", ExpectSeq: seqPtr(2),
		},
		{
			Name: "reject_refound_without_reset", OrganizationID: orgID, UserRosterSet: "initial",
			Records:     toOrgRecordVectors([]Record{found, sign(1, foundHash[:], KindRefound, aliceAdmin, alice.dev1)}),
			ExpectError: "invalid_refound", ExpectSeq: seqPtr(1),
		},
		{
			Name: "reject_refound_by_device_the_reset_revoked", OrganizationID: orgID, UserRosterSet: "reset",
			Records:     toOrgRecordVectors([]Record{found, sign(1, foundHash[:], KindRefound, aliceAdmin, alice.dev2)}),
			ExpectError: "signer_device_revoked", ExpectSeq: seqPtr(1),
		},
	}
}
