package deviceroster_test

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/recurser/bossalib/contract/cloud/deviceroster"
)

const sharedVectorsPath = "../../../../lib/bossalib/contract/cloud/deviceroster/testdata/vectors.json"

type deviceIDVector struct {
	Name       string `json:"name"`
	SigningPub string `json:"signingPub"`
	DeviceID   string `json:"deviceID"`
}

type legacyDeviceIDVector struct {
	Name       string `json:"name"`
	SealingPub string `json:"sealingPub"`
	DeviceID   string `json:"deviceID"`
}

type fingerprintVector struct {
	Name        string `json:"name"`
	SigningPub  string `json:"signingPub"`
	SealingPub  string `json:"sealingPub"`
	Fingerprint string `json:"fingerprint"`
}

type entryFieldsVector struct {
	Version     uint8                   `json:"version"`
	UserScope   string                  `json:"userScope"`
	Seq         uint64                  `json:"seq"`
	PrevHash    string                  `json:"prevHash"`
	Kind        deviceroster.EntryKind  `json:"kind"`
	DeviceID    string                  `json:"deviceID"`
	DeviceKind  deviceroster.DeviceKind `json:"deviceKind"`
	Label       string                  `json:"label"`
	SigningPub  string                  `json:"signingPub"`
	SealingPub  string                  `json:"sealingPub"`
	CloudID     string                  `json:"cloudID"`
	RecoveryPub string                  `json:"recoveryPub"`
	CreatedAt   uint64                  `json:"createdAt"`
	Signer      string                  `json:"signer"`
}

type entryVector struct {
	Name       string            `json:"name"`
	Entry      entryFieldsVector `json:"entry"`
	SignerSeed string            `json:"signerSeed"`
	Canonical  string            `json:"canonical"`
	EntryHash  string            `json:"entryHash"`
	Signature  string            `json:"signature"`
}

type sasVector struct {
	Name                string `json:"name"`
	RequestID           string `json:"requestID"`
	ApproverSigningPub  string `json:"approverSigningPub"`
	RequesterSigningPub string `json:"requesterSigningPub"`
	RequesterSealingPub string `json:"requesterSealingPub"`
	NonceA              string `json:"nonceA"`
	NonceB              string `json:"nonceB"`
	CommitA             string `json:"commitA"`
	Code                string `json:"code"`
}

type joinPayloadFieldsVector struct {
	Version    uint8                   `json:"version"`
	RequestID  string                  `json:"requestID"`
	DeviceKind deviceroster.DeviceKind `json:"deviceKind"`
	SigningPub string                  `json:"signingPub"`
	SealingPub string                  `json:"sealingPub"`
	Label      string                  `json:"label"`
}

type joinPayloadVector struct {
	Name    string                  `json:"name"`
	Payload joinPayloadFieldsVector `json:"payload"`
	Encoded string                  `json:"encoded"`
}

type recordVector struct {
	Entry     string `json:"entry"`
	Signature string `json:"signature"`
}

type headVector struct {
	Seq  uint64 `json:"seq"`
	Hash string `json:"hash"`
}

type verifyCaseVector struct {
	Name                string         `json:"name"`
	UserScope           string         `json:"userScope"`
	Records             []recordVector `json:"records"`
	Pinned              *headVector    `json:"pinned,omitempty"`
	ExpectValid         bool           `json:"expectValid"`
	ExpectError         string         `json:"expectError,omitempty"`
	ExpectedHead        *headVector    `json:"expectedHead,omitempty"`
	ExpectedActiveIDs   []string       `json:"expectedActiveIDs,omitempty"`
	ExpectedRevokedIDs  []string       `json:"expectedRevokedIDs,omitempty"`
	ExpectedPendingIDs  []string       `json:"expectedPendingIDs,omitempty"`
	ExpectedTrustedHead *headVector    `json:"expectedTrustedHead,omitempty"`
	ExpectedRecoveryPub string         `json:"expectedRecoveryPub,omitempty"`
}

type vectorFile struct {
	Version         int                    `json:"version"`
	DeviceIDs       []deviceIDVector       `json:"deviceIDs"`
	LegacyDeviceIDs []legacyDeviceIDVector `json:"legacyDeviceIDs"`
	Fingerprints    []fingerprintVector    `json:"fingerprints"`
	Entries         []entryVector          `json:"entries"`
	SAS             []sasVector            `json:"sas"`
	JoinPayloads    []joinPayloadVector    `json:"joinPayloads"`
	VerifyCases     []verifyCaseVector     `json:"verifyCases"`
}

func loadVectors(t *testing.T) vectorFile {
	t.Helper()
	data, err := os.ReadFile(sharedVectorsPath)
	if err != nil {
		t.Fatalf("read %s: %v", sharedVectorsPath, err)
	}
	var v vectorFile
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("unmarshal %s: %v", sharedVectorsPath, err)
	}
	if v.Version != 1 {
		t.Fatalf("unsupported vector version %d", v.Version)
	}
	if len(v.DeviceIDs) == 0 || len(v.LegacyDeviceIDs) == 0 || len(v.Fingerprints) == 0 ||
		len(v.Entries) == 0 || len(v.SAS) == 0 || len(v.JoinPayloads) == 0 || len(v.VerifyCases) == 0 {
		t.Fatalf("shared vectors missing required sections")
	}
	return v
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

func decodeRecords(t *testing.T, raw []recordVector) []deviceroster.Record {
	t.Helper()
	records := make([]deviceroster.Record, 0, len(raw))
	for _, rv := range raw {
		records = append(records, deviceroster.Record{
			Entry:     mustHex(t, rv.Entry),
			Signature: mustHex(t, rv.Signature),
		})
	}
	return records
}

func TestVectorPrimitives_DeviceRoster_AC284501(t *testing.T) {
	v := loadVectors(t)
	checkIDAndFingerprintVectors(t, v)
	checkEntryVectors(t, v)
	checkSASVectors(t, v)
	checkJoinPayloadVectors(t, v)
}

func checkIDAndFingerprintVectors(t *testing.T, v vectorFile) {
	t.Helper()
	for _, tc := range v.DeviceIDs {
		got, err := deviceroster.DeviceID(mustHex(t, tc.SigningPub))
		if err != nil || got != tc.DeviceID {
			t.Fatalf("deviceID[%s] = (%q, %v), want %q", tc.Name, got, err, tc.DeviceID)
		}
	}
	for _, tc := range v.LegacyDeviceIDs {
		got, err := deviceroster.LegacyDeviceID(mustHex(t, tc.SealingPub))
		if err != nil || got != tc.DeviceID {
			t.Fatalf("legacyDeviceID[%s] = (%q, %v), want %q", tc.Name, got, err, tc.DeviceID)
		}
	}
	for _, tc := range v.Fingerprints {
		got, err := deviceroster.Fingerprint(mustHex(t, tc.SigningPub), mustHex(t, tc.SealingPub))
		if err != nil || got != tc.Fingerprint {
			t.Fatalf("fingerprint[%s] = (%q, %v), want %q", tc.Name, got, err, tc.Fingerprint)
		}
	}
}

func checkEntryVectors(t *testing.T, v vectorFile) {
	t.Helper()
	for _, tc := range v.Entries {
		entry := deviceroster.Entry{
			Version:     tc.Entry.Version,
			UserScope:   tc.Entry.UserScope,
			Seq:         tc.Entry.Seq,
			PrevHash:    mustHex(t, tc.Entry.PrevHash),
			Kind:        tc.Entry.Kind,
			DeviceID:    tc.Entry.DeviceID,
			DeviceKind:  tc.Entry.DeviceKind,
			Label:       tc.Entry.Label,
			SigningPub:  mustHex(t, tc.Entry.SigningPub),
			SealingPub:  mustHex(t, tc.Entry.SealingPub),
			CloudID:     tc.Entry.CloudID,
			RecoveryPub: mustHex(t, tc.Entry.RecoveryPub),
			CreatedAt:   tc.Entry.CreatedAt,
			Signer:      tc.Entry.Signer,
		}
		raw, err := deviceroster.Encode(entry)
		if err != nil {
			t.Fatalf("entry[%s] Encode: %v", tc.Name, err)
		}
		if hex.EncodeToString(raw) != tc.Canonical {
			t.Fatalf("entry[%s] canonical mismatch", tc.Name)
		}
		sum := deviceroster.EntryHash(raw)
		if hex.EncodeToString(sum[:]) != tc.EntryHash {
			t.Fatalf("entry[%s] entryHash mismatch", tc.Name)
		}
		decoded, err := deviceroster.Decode(raw)
		if err != nil || !reflect.DeepEqual(decoded, entry) {
			t.Fatalf("entry[%s] Decode = (%+v, %v), want %+v", tc.Name, decoded, err, entry)
		}
		key := ed25519.NewKeyFromSeed(mustHex(t, tc.SignerSeed))
		rec, err := deviceroster.Sign(entry, key)
		if err != nil || !bytes.Equal(rec.Entry, raw) || hex.EncodeToString(rec.Signature) != tc.Signature {
			t.Fatalf("entry[%s] Sign mismatch: err=%v", tc.Name, err)
		}
	}
}

func checkSASVectors(t *testing.T, v vectorFile) {
	t.Helper()
	for _, tc := range v.SAS {
		nonceA := mustHex(t, tc.NonceA)
		commit, err := deviceroster.Commit(nonceA)
		if err != nil || hex.EncodeToString(commit[:]) != tc.CommitA {
			t.Fatalf("sas[%s] Commit mismatch: err=%v", tc.Name, err)
		}
		if !deviceroster.VerifyCommit(commit[:], nonceA) {
			t.Fatalf("sas[%s] VerifyCommit returned false for valid commit", tc.Name)
		}
		tampered := commit
		tampered[0] ^= 0x01
		if deviceroster.VerifyCommit(tampered[:], nonceA) {
			t.Fatalf("sas[%s] VerifyCommit accepted tampered commit", tc.Name)
		}
		code, err := deviceroster.SAS(
			tc.RequestID,
			mustHex(t, tc.ApproverSigningPub),
			mustHex(t, tc.RequesterSigningPub),
			mustHex(t, tc.RequesterSealingPub),
			nonceA,
			mustHex(t, tc.NonceB),
		)
		if err != nil || code != tc.Code {
			t.Fatalf("sas[%s] = (%q, %v), want %q", tc.Name, code, err, tc.Code)
		}
	}
}

func checkJoinPayloadVectors(t *testing.T, v vectorFile) {
	t.Helper()
	for _, tc := range v.JoinPayloads {
		payload := deviceroster.JoinPayload{
			Version:    tc.Payload.Version,
			RequestID:  tc.Payload.RequestID,
			DeviceKind: tc.Payload.DeviceKind,
			SigningPub: mustHex(t, tc.Payload.SigningPub),
			SealingPub: mustHex(t, tc.Payload.SealingPub),
			Label:      tc.Payload.Label,
		}
		encoded, err := deviceroster.EncodeJoinPayload(payload)
		if err != nil || encoded != tc.Encoded {
			t.Fatalf("joinPayload[%s] Encode = (%q, %v), want %q", tc.Name, encoded, err, tc.Encoded)
		}
		decoded, err := deviceroster.DecodeJoinPayload(tc.Encoded)
		if err != nil || !reflect.DeepEqual(decoded, payload) {
			t.Fatalf("joinPayload[%s] Decode = (%+v, %v), want %+v", tc.Name, decoded, err, payload)
		}
	}
}

func TestVerifyVectors_DeviceRoster_AC284502(t *testing.T) {
	v := loadVectors(t)
	errByCode := map[string]error{
		"empty_chain":             deviceroster.ErrEmptyChain,
		"invalid_entry":           deviceroster.ErrInvalidEntry,
		"wrong_user_scope":        deviceroster.ErrWrongUserScope,
		"bad_sequence":            deviceroster.ErrBadSequence,
		"bad_prev_hash":           deviceroster.ErrBadPrevHash,
		"bad_signature":           deviceroster.ErrBadSignature,
		"invalid_genesis":         deviceroster.ErrInvalidGenesis,
		"unauthorized_signer":     deviceroster.ErrUnauthorizedSigner,
		"signer_revoked":          deviceroster.ErrSignerRevoked,
		"recovery_not_allowed":    deviceroster.ErrRecoveryNotAllowed,
		"no_recovery_key":         deviceroster.ErrNoRecoveryKey,
		"device_id_mismatch":      deviceroster.ErrDeviceIDMismatch,
		"duplicate_device":        deviceroster.ErrDuplicateDevice,
		"duplicate_cloud_id":      deviceroster.ErrDuplicateCloudID,
		"device_not_found":        deviceroster.ErrDeviceNotFound,
		"already_revoked":         deviceroster.ErrAlreadyRevoked,
		"rollback":                deviceroster.ErrRollback,
		"sealing_key_already_set": deviceroster.ErrSealingKeyAlreadySet,
	}

	for _, tc := range v.VerifyCases {
		t.Run(tc.Name, func(t *testing.T) {
			records := decodeRecords(t, tc.Records)
			var pinned *deviceroster.Head
			if tc.Pinned != nil {
				var h [32]byte
				copy(h[:], mustHex(t, tc.Pinned.Hash))
				pinned = &deviceroster.Head{Seq: tc.Pinned.Seq, Hash: h}
			}

			roster, err := deviceroster.Verify(tc.UserScope, records, pinned)
			if tc.ExpectValid {
				if err != nil {
					t.Fatalf("Verify(%s) unexpected error: %v", tc.Name, err)
				}
				assertVerifiedRoster(t, roster, tc)
				return
			}
			wantErr, ok := errByCode[tc.ExpectError]
			if !ok {
				t.Fatalf("unknown expectError code %q", tc.ExpectError)
			}
			if !errors.Is(err, wantErr) {
				t.Fatalf("Verify(%s) error = %v, want %v", tc.Name, err, wantErr)
			}
		})
	}
}

func assertVerifiedRoster(t *testing.T, roster *deviceroster.Roster, tc verifyCaseVector) {
	t.Helper()
	if tc.ExpectedHead != nil {
		gotHead := roster.Head()
		if gotHead.Seq != tc.ExpectedHead.Seq || hex.EncodeToString(gotHead.Hash[:]) != tc.ExpectedHead.Hash {
			t.Fatalf("head = (%d, %x), want (%d, %s)", gotHead.Seq, gotHead.Hash, tc.ExpectedHead.Seq, tc.ExpectedHead.Hash)
		}
	}

	if tc.ExpectedTrustedHead != nil {
		got := roster.TrustedHead()
		if got.Seq != tc.ExpectedTrustedHead.Seq || hex.EncodeToString(got.Hash[:]) != tc.ExpectedTrustedHead.Hash {
			t.Fatalf("trusted head = (%d, %x), want (%d, %s)", got.Seq, got.Hash, tc.ExpectedTrustedHead.Seq, tc.ExpectedTrustedHead.Hash)
		}
	}

	var gotActive, gotPending, gotRevoked []string
	activeCloudIDs := make(map[string]string)
	for _, d := range roster.Devices() {
		if d.Pending {
			gotPending = append(gotPending, d.ID)
			if _, ok := roster.Active(d.ID); ok {
				t.Fatalf("Active(%s) returned true for pending device", d.ID)
			}
			continue
		}
		if d.Active {
			gotActive = append(gotActive, d.ID)
			activeDev, ok := roster.Active(d.ID)
			if !ok || !reflect.DeepEqual(activeDev, d) {
				t.Fatalf("Active(%s) = (%+v, %v), want %+v", d.ID, activeDev, ok, d)
			}
			if d.CloudID != "" {
				activeCloudIDs[d.CloudID] = d.ID
				byCloud, ok := roster.ByCloudID(d.CloudID)
				if !ok || !reflect.DeepEqual(byCloud, d) {
					t.Fatalf("ByCloudID(%s) = (%+v, %v), want %+v", d.CloudID, byCloud, ok, d)
				}
			}
			continue
		}
		gotRevoked = append(gotRevoked, d.ID)
		if d.RevokedSeq == nil {
			t.Fatalf("revoked device %s has nil RevokedSeq", d.ID)
		}
		if _, ok := roster.Active(d.ID); ok {
			t.Fatalf("Active(%s) returned true for revoked device", d.ID)
		}
	}
	for _, d := range roster.Devices() {
		if !d.Active && d.CloudID != "" {
			if _, reused := activeCloudIDs[d.CloudID]; !reused {
				if _, ok := roster.ByCloudID(d.CloudID); ok {
					t.Fatalf("ByCloudID(%s) returned revoked device %s", d.CloudID, d.ID)
				}
			}
		}
	}

	if !reflect.DeepEqual(gotActive, tc.ExpectedActiveIDs) {
		t.Fatalf("active IDs = %v, want %v", gotActive, tc.ExpectedActiveIDs)
	}
	if !reflect.DeepEqual(gotPending, tc.ExpectedPendingIDs) {
		t.Fatalf("pending IDs = %v, want %v", gotPending, tc.ExpectedPendingIDs)
	}
	if !reflect.DeepEqual(gotRevoked, tc.ExpectedRevokedIDs) {
		t.Fatalf("revoked IDs = %v, want %v", gotRevoked, tc.ExpectedRevokedIDs)
	}
	if hex.EncodeToString(roster.RecoveryKey()) != tc.ExpectedRecoveryPub {
		t.Fatalf("recoveryPub = %x, want %s", roster.RecoveryKey(), tc.ExpectedRecoveryPub)
	}
}

func TestCheckNextVectors_DeviceRoster_AC284503(t *testing.T) {
	v := loadVectors(t)
	checked := 0
	for _, tc := range v.VerifyCases {
		if !tc.ExpectValid {
			continue
		}
		checked++
		records := decodeRecords(t, tc.Records)
		var prev *deviceroster.Head
		for i, rec := range records {
			head, entry, err := deviceroster.CheckNext(tc.UserScope, prev, rec)
			if err != nil {
				t.Fatalf("CheckNext(%s, seq=%d) unexpected error: %v", tc.Name, i, err)
			}
			wantHash := deviceroster.EntryHash(rec.Entry)
			if head.Seq != uint64(i) || head.Hash != wantHash {
				t.Fatalf("CheckNext(%s, seq=%d) head = (%d, %x), want (%d, %x)", tc.Name, i, head.Seq, head.Hash, i, wantHash)
			}
			if entry.UserScope != tc.UserScope || entry.Seq != uint64(i) {
				t.Fatalf("CheckNext(%s, seq=%d) entry = (scope=%q, seq=%d)", tc.Name, i, entry.UserScope, entry.Seq)
			}
			next := head
			prev = &next
		}
		if tc.ExpectedHead != nil && (prev == nil || prev.Seq != tc.ExpectedHead.Seq || hex.EncodeToString(prev.Hash[:]) != tc.ExpectedHead.Hash) {
			t.Fatalf("CheckNext(%s) final head = %+v, want %+v", tc.Name, prev, tc.ExpectedHead)
		}
		if len(records) >= 2 {
			assertCheckNextRejections(t, tc.UserScope, records)
		}
	}
	if checked == 0 {
		t.Fatal("expected at least one valid verifyCase in shared vectors")
	}
}

func assertCheckNextRejections(t *testing.T, userScope string, records []deviceroster.Record) {
	t.Helper()
	if _, _, err := deviceroster.CheckNext("wrong_scope", nil, records[0]); !errors.Is(err, deviceroster.ErrWrongUserScope) {
		t.Fatalf("wrong scope error = %v, want ErrWrongUserScope", err)
	}
	if _, _, err := deviceroster.CheckNext(userScope, nil, records[1]); !errors.Is(err, deviceroster.ErrBadSequence) {
		t.Fatalf("non-zero first seq error = %v, want ErrBadSequence", err)
	}
	head0, _, err := deviceroster.CheckNext(userScope, nil, records[0])
	if err != nil {
		t.Fatalf("CheckNext genesis: %v", err)
	}
	badPrev := head0
	badPrev.Hash[0] ^= 0xff
	if _, _, err := deviceroster.CheckNext(userScope, &badPrev, records[1]); !errors.Is(err, deviceroster.ErrBadPrevHash) {
		t.Fatalf("bad prev_hash error = %v, want ErrBadPrevHash", err)
	}
	shortSig := deviceroster.Record{Entry: records[1].Entry, Signature: records[1].Signature[:10]}
	if _, _, err := deviceroster.CheckNext(userScope, &head0, shortSig); !errors.Is(err, deviceroster.ErrBadSignature) {
		t.Fatalf("short signature error = %v, want ErrBadSignature", err)
	}
}
