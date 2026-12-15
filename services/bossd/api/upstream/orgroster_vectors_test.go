package upstream

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"

	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
)

const orgRosterVectorsRelPath = "../../../../lib/bossalib/contract/cloud/orgroster/testdata/vectors.json"

type orgRosterRecordVector struct {
	Entry     string `json:"entry"`
	Signature string `json:"signature"`
}

type orgRosterHeadVector struct {
	Seq  uint64 `json:"seq"`
	Hash string `json:"hash"`
}

type orgRosterUserRosterVector struct {
	Name       string                  `json:"name"`
	UserScope  string                  `json:"userScope"`
	RosterRoot string                  `json:"rosterRoot"`
	Records    []orgRosterRecordVector `json:"records"`
	Pinned     *orgRosterHeadVector    `json:"pinned,omitempty"`
}

type orgRosterSubjectVector struct {
	UserID     string         `json:"userID"`
	Role       orgroster.Role `json:"role"`
	RosterRoot string         `json:"rosterRoot"`
}

type orgRosterEntryFieldsVector struct {
	Version        uint8                  `json:"version"`
	OrganizationID string                 `json:"organizationID"`
	Seq            uint64                 `json:"seq"`
	PrevHash       string                 `json:"prevHash"`
	Kind           orgroster.EntryKind    `json:"kind"`
	Subject        orgRosterSubjectVector `json:"subject"`
	CreatedAt      uint64                 `json:"createdAt"`
	SignerUserID   string                 `json:"signerUserID"`
	SignerDeviceID string                 `json:"signerDeviceID"`
}

type orgRosterEntryVector struct {
	Name       string                     `json:"name"`
	Entry      orgRosterEntryFieldsVector `json:"entry"`
	SignerSeed string                     `json:"signerSeed"`
	Canonical  string                     `json:"canonical"`
	EntryHash  string                     `json:"entryHash"`
	Signature  string                     `json:"signature"`
}

type orgRosterExpectedMemberVector struct {
	UserID     string         `json:"userID"`
	Role       orgroster.Role `json:"role"`
	RosterRoot string         `json:"rosterRoot"`
}

type orgRosterVerifyCaseVector struct {
	Name            string                          `json:"name"`
	OrganizationID  string                          `json:"organizationID"`
	UserRosterSet   string                          `json:"userRosterSet"`
	Records         []orgRosterRecordVector         `json:"records"`
	Pinned          *orgRosterHeadVector            `json:"pinned,omitempty"`
	ExpectValid     bool                            `json:"expectValid"`
	ExpectError     string                          `json:"expectError,omitempty"`
	ExpectSeq       *uint64                         `json:"expectSeq,omitempty"`
	ExpectedHead    *orgRosterHeadVector            `json:"expectedHead,omitempty"`
	ExpectedMembers []orgRosterExpectedMemberVector `json:"expectedMembers,omitempty"`
	// A pending refound projects no members until its own member trusts it.
	ExpectPendingRefound bool   `json:"expectPendingRefound,omitempty"`
	MemberUserID         string `json:"memberUserID,omitempty"`
}

type orgRosterVectorFile struct {
	Version        int                         `json:"version"`
	UserRosters    []orgRosterUserRosterVector `json:"userRosters"`
	UserRosterSets map[string][]string         `json:"userRosterSets"`
	Entries        []orgRosterEntryVector      `json:"entries"`
	VerifyCases    []orgRosterVerifyCaseVector `json:"verifyCases"`
}

type orgRosterVerifiedUser struct {
	userScope string
	root      [32]byte
	roster    *deviceroster.Roster
}

type orgRosterLookupKey struct {
	userID string
	root   [32]byte
}

func TestOrgRosterVectors(t *testing.T) {
	v := loadOrgRosterVectors(t)
	userRosters := verifyOrgRosterUserFixtures(t, v.UserRosters)
	verifyOrgRosterEntryFixtures(t, v.Entries)
	verifyOrgRosterCaseFixtures(t, v, userRosters)
}

func loadOrgRosterVectors(t *testing.T) orgRosterVectorFile {
	t.Helper()
	data, err := os.ReadFile(orgRosterVectorsRelPath)
	if err != nil {
		t.Fatalf("read %s: %v", orgRosterVectorsRelPath, err)
	}
	var v orgRosterVectorFile
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("unmarshal %s: %v", orgRosterVectorsRelPath, err)
	}
	if v.Version != 1 {
		t.Fatalf("unsupported orgroster vector version %d", v.Version)
	}
	if len(v.UserRosters) == 0 || len(v.UserRosterSets) == 0 || len(v.Entries) == 0 || len(v.VerifyCases) == 0 {
		t.Fatal("shared orgroster vectors missing required sections")
	}
	return v
}

func mustDecodeOrgRosterHex(t *testing.T, s string) []byte {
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

func mustDecodeOrgRosterHash(t *testing.T, s string) [32]byte {
	t.Helper()
	raw := mustDecodeOrgRosterHex(t, s)
	if len(raw) != 32 {
		t.Fatalf("hash length %d, want 32", len(raw))
	}
	var out [32]byte
	copy(out[:], raw)
	return out
}

func verifyOrgRosterUserFixtures(t *testing.T, fixtures []orgRosterUserRosterVector) map[string]orgRosterVerifiedUser {
	t.Helper()
	out := make(map[string]orgRosterVerifiedUser, len(fixtures))
	for _, ur := range fixtures {
		root := mustDecodeOrgRosterHash(t, ur.RosterRoot)
		recs := make([]deviceroster.Record, 0, len(ur.Records))
		for _, rv := range ur.Records {
			recs = append(recs, deviceroster.Record{
				Entry:     mustDecodeOrgRosterHex(t, rv.Entry),
				Signature: mustDecodeOrgRosterHex(t, rv.Signature),
			})
		}
		pin := &deviceroster.Head{Seq: 0, Hash: root}
		if ur.Pinned != nil {
			pin = &deviceroster.Head{Seq: ur.Pinned.Seq, Hash: mustDecodeOrgRosterHash(t, ur.Pinned.Hash)}
		}
		dr, err := deviceroster.Verify(ur.UserScope, recs, pin)
		if err != nil {
			t.Fatalf("userRoster[%s] deviceroster.Verify: %v", ur.Name, err)
		}
		out[ur.Name] = orgRosterVerifiedUser{userScope: ur.UserScope, root: root, roster: dr}
	}
	return out
}

func verifyOrgRosterEntryFixtures(t *testing.T, entries []orgRosterEntryVector) {
	t.Helper()
	for _, tc := range entries {
		entry := orgroster.Entry{
			Version:        tc.Entry.Version,
			OrganizationID: tc.Entry.OrganizationID,
			Seq:            tc.Entry.Seq,
			PrevHash:       mustDecodeOrgRosterHex(t, tc.Entry.PrevHash),
			Kind:           tc.Entry.Kind,
			Subject: orgroster.Subject{
				UserID:     tc.Entry.Subject.UserID,
				Role:       tc.Entry.Subject.Role,
				RosterRoot: mustDecodeOrgRosterHex(t, tc.Entry.Subject.RosterRoot),
			},
			CreatedAt:      tc.Entry.CreatedAt,
			SignerUserID:   tc.Entry.SignerUserID,
			SignerDeviceID: tc.Entry.SignerDeviceID,
		}
		raw, err := orgroster.Encode(entry)
		if err != nil {
			t.Fatalf("entry[%s] Encode: %v", tc.Name, err)
		}
		if hex.EncodeToString(raw) != tc.Canonical {
			t.Fatalf("entry[%s] canonical mismatch", tc.Name)
		}
		sum := orgroster.EntryHash(raw)
		if hex.EncodeToString(sum[:]) != tc.EntryHash {
			t.Fatalf("entry[%s] entryHash mismatch", tc.Name)
		}
		decoded, err := orgroster.Decode(raw)
		if err != nil || !reflect.DeepEqual(decoded, entry) {
			t.Fatalf("entry[%s] Decode = (%+v, %v), want %+v", tc.Name, decoded, err, entry)
		}
		key := ed25519.NewKeyFromSeed(mustDecodeOrgRosterHex(t, tc.SignerSeed))
		rec, err := orgroster.Sign(entry, key)
		if err != nil || !bytes.Equal(rec.Entry, raw) || hex.EncodeToString(rec.Signature) != tc.Signature {
			t.Fatalf("entry[%s] Sign mismatch: err=%v", tc.Name, err)
		}
	}
}

func verifyOrgRosterCaseFixtures(t *testing.T, v orgRosterVectorFile, byName map[string]orgRosterVerifiedUser) {
	t.Helper()
	errByCode := orgRosterSentinelByCode()
	for _, tc := range v.VerifyCases {
		t.Run(tc.Name, func(t *testing.T) {
			records := decodeOrgRosterRecords(t, tc.Records)
			var pinned *orgroster.Head
			if tc.Pinned != nil {
				pinned = &orgroster.Head{
					Seq:  tc.Pinned.Seq,
					Hash: mustDecodeOrgRosterHash(t, tc.Pinned.Hash),
				}
			}
			rosters := buildOrgRosterResolver(t, v.UserRosterSets[tc.UserRosterSet], byName)

			roster, err := orgroster.Verify(tc.OrganizationID, records, pinned, rosters)
			if tc.ExpectValid && tc.ExpectPendingRefound {
				if _, pending := roster.PendingRefound(); err != nil || !pending || len(roster.Members()) != 0 {
					t.Fatalf("Verify(%s) = (%v, %v), want a pending refound and no members", tc.Name, roster, err)
				}
				roster, err = orgroster.VerifyAsMember(tc.OrganizationID, records, pinned, rosters, tc.MemberUserID)
			}
			if tc.ExpectValid {
				if err != nil {
					t.Fatalf("Verify(%s) unexpected error: %v", tc.Name, err)
				}
				assertOrgRosterProjection(t, roster, tc)
				return
			}
			assertOrgRosterRejected(t, err, errByCode, tc)
		})
	}
}

func orgRosterSentinelByCode() map[string]error {
	return map[string]error{
		"empty_chain":           orgroster.ErrEmptyChain,
		"invalid_entry":         orgroster.ErrInvalidEntry,
		"wrong_organization":    orgroster.ErrWrongOrganization,
		"bad_sequence":          orgroster.ErrBadSequence,
		"bad_prev_hash":         orgroster.ErrBadPrevHash,
		"bad_signature":         orgroster.ErrBadSignature,
		"invalid_found":         orgroster.ErrInvalidFound,
		"unauthorized_signer":   orgroster.ErrUnauthorizedSigner,
		"signer_not_admin":      orgroster.ErrSignerNotAdmin,
		"signer_removed":        orgroster.ErrSignerRemoved,
		"signer_device_revoked": orgroster.ErrSignerDeviceRevoked,
		"roster_unavailable":    orgroster.ErrRosterUnavailable,
		"member_already_exists": orgroster.ErrMemberAlreadyExists,
		"member_not_found":      orgroster.ErrMemberNotFound,
		"last_admin":            orgroster.ErrLastAdmin,
		"rollback":              orgroster.ErrRollback,
		"fork":                  orgroster.ErrFork,
		"invalid_refound":       orgroster.ErrInvalidRefound,
	}
}

func decodeOrgRosterRecords(t *testing.T, raw []orgRosterRecordVector) []orgroster.Record {
	t.Helper()
	records := make([]orgroster.Record, 0, len(raw))
	for _, rv := range raw {
		records = append(records, orgroster.Record{
			Entry:     mustDecodeOrgRosterHex(t, rv.Entry),
			Signature: mustDecodeOrgRosterHex(t, rv.Signature),
		})
	}
	return records
}

func buildOrgRosterResolver(t *testing.T, names []string, byName map[string]orgRosterVerifiedUser) orgroster.UserRosters {
	t.Helper()
	index := make(map[orgRosterLookupKey]*deviceroster.Roster, len(names))
	for _, name := range names {
		ur, ok := byName[name]
		if !ok {
			t.Fatalf("unknown userRoster %q in set", name)
		}
		index[orgRosterLookupKey{userID: ur.userScope, root: ur.root}] = ur.roster
	}
	return orgroster.UserRostersFunc(func(userID string, root [32]byte) (*deviceroster.Roster, error) {
		r, ok := index[orgRosterLookupKey{userID: userID, root: root}]
		if !ok {
			return nil, fmt.Errorf("roster not found for %s", userID)
		}
		return r, nil
	})
}

func assertOrgRosterProjection(t *testing.T, roster *orgroster.Roster, tc orgRosterVerifyCaseVector) {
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

func assertOrgRosterRejected(t *testing.T, err error, errByCode map[string]error, tc orgRosterVerifyCaseVector) {
	t.Helper()
	wantErr, ok := errByCode[tc.ExpectError]
	if !ok {
		t.Fatalf("unknown expectError code %q", tc.ExpectError)
	}
	if tc.ExpectSeq == nil {
		t.Fatalf("case %s missing expectSeq", tc.Name)
	}
	if !errors.Is(err, wantErr) {
		t.Fatalf("Verify(%s) error = %v, want %v", tc.Name, err, wantErr)
	}
	var ve *orgroster.VerificationError
	if !errors.As(err, &ve) {
		t.Fatalf("Verify(%s) error %T is not *orgroster.VerificationError", tc.Name, err)
	}
	if ve.Seq != *tc.ExpectSeq {
		t.Fatalf("Verify(%s) VerificationError.Seq = %d, want %d", tc.Name, ve.Seq, *tc.ExpectSeq)
	}
}
