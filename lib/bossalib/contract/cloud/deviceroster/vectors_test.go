package deviceroster

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"reflect"
	"strings"
	"testing"
)

var updateVectors = flag.Bool("update", false, "regenerate deviceroster interoperability vectors")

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
	Version     uint8      `json:"version"`
	UserScope   string     `json:"userScope"`
	Seq         uint64     `json:"seq"`
	PrevHash    string     `json:"prevHash"`
	Kind        EntryKind  `json:"kind"`
	DeviceID    string     `json:"deviceID"`
	DeviceKind  DeviceKind `json:"deviceKind"`
	Label       string     `json:"label"`
	SigningPub  string     `json:"signingPub"`
	SealingPub  string     `json:"sealingPub"`
	CloudID     string     `json:"cloudID"`
	RecoveryPub string     `json:"recoveryPub"`
	CreatedAt   uint64     `json:"createdAt"`
	Signer      string     `json:"signer"`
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
	Version    uint8      `json:"version"`
	RequestID  string     `json:"requestID"`
	DeviceKind DeviceKind `json:"deviceKind"`
	SigningPub string     `json:"signingPub"`
	SealingPub string     `json:"sealingPub"`
	Label      string     `json:"label"`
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

type sealingVector struct {
	DeviceID   string `json:"deviceID"`
	AddedSeq   uint64 `json:"addedSeq"`
	SealingPub string `json:"sealingPub"`
}

type verifyCaseVector struct {
	Name                string          `json:"name"`
	UserScope           string          `json:"userScope"`
	Records             []recordVector  `json:"records"`
	Pinned              *headVector     `json:"pinned,omitempty"`
	ExpectValid         bool            `json:"expectValid"`
	ExpectError         string          `json:"expectError,omitempty"`
	ExpectedHead        *headVector     `json:"expectedHead,omitempty"`
	ExpectedActiveIDs   []string        `json:"expectedActiveIDs,omitempty"`
	ExpectedRevokedIDs  []string        `json:"expectedRevokedIDs,omitempty"`
	ExpectedPendingIDs  []string        `json:"expectedPendingIDs,omitempty"`
	ExpectedTrustedHead *headVector     `json:"expectedTrustedHead,omitempty"`
	ExpectedRecoveryPub string          `json:"expectedRecoveryPub,omitempty"`
	ExpectedSealing     []sealingVector `json:"expectedSealing,omitempty"`
}

type vectorFile struct {
	Version         int                    `json:"version"`
	Encoding        string                 `json:"encoding"`
	DeviceIDs       []deviceIDVector       `json:"deviceIDs"`
	LegacyDeviceIDs []legacyDeviceIDVector `json:"legacyDeviceIDs"`
	Fingerprints    []fingerprintVector    `json:"fingerprints"`
	Entries         []entryVector          `json:"entries"`
	SAS             []sasVector            `json:"sas"`
	JoinPayloads    []joinPayloadVector    `json:"joinPayloads"`
	VerifyCases     []verifyCaseVector     `json:"verifyCases"`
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

func deterministicX25519Pub(t *testing.T, fill byte) []byte {
	t.Helper()
	k, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{fill}, 32))
	if err != nil {
		t.Fatalf("x25519 key: %v", err)
	}
	return k.PublicKey().Bytes()
}

func TestVectors(t *testing.T) {
	const path = "testdata/vectors.json"
	if *updateVectors {
		v := generateVectors(t)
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
	if want := generateVectors(t); !reflect.DeepEqual(v, want) {
		t.Fatalf("checked-in %s drifted from deterministic generator; run with -update", path)
	}

	verifyIDVectors(t, v)
	verifyEntryVectors(t, v)
	verifySASAndJoinPayloadVectors(t, v)
	verifyChainCaseVectors(t, v)
}

func verifyIDVectors(t *testing.T, v vectorFile) {
	t.Helper()
	for _, tc := range v.DeviceIDs {
		got, err := DeviceID(mustHex(t, tc.SigningPub))
		if err != nil || got != tc.DeviceID {
			t.Fatalf("deviceID[%s] = (%q, %v), want %q", tc.Name, got, err, tc.DeviceID)
		}
	}
	for _, tc := range v.LegacyDeviceIDs {
		got, err := LegacyDeviceID(mustHex(t, tc.SealingPub))
		if err != nil || got != tc.DeviceID {
			t.Fatalf("legacyDeviceID[%s] = (%q, %v), want %q", tc.Name, got, err, tc.DeviceID)
		}
	}
	for _, tc := range v.Fingerprints {
		got, err := Fingerprint(mustHex(t, tc.SigningPub), mustHex(t, tc.SealingPub))
		if err != nil || got != tc.Fingerprint {
			t.Fatalf("fingerprint[%s] = (%q, %v), want %q", tc.Name, got, err, tc.Fingerprint)
		}
	}
}

func verifyEntryVectors(t *testing.T, v vectorFile) {
	t.Helper()
	for _, tc := range v.Entries {
		entry := Entry{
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
		raw, err := Encode(entry)
		if err != nil {
			t.Fatalf("entry[%s] Encode: %v", tc.Name, err)
		}
		if hex.EncodeToString(raw) != tc.Canonical {
			t.Fatalf("entry[%s] canonical mismatch", tc.Name)
		}
		decoded, err := Decode(raw)
		if err != nil || !reflect.DeepEqual(decoded, entry) {
			t.Fatalf("entry[%s] Decode mismatch: got %+v err %v", tc.Name, decoded, err)
		}
		sum := EntryHash(raw)
		if hex.EncodeToString(sum[:]) != tc.EntryHash {
			t.Fatalf("entry[%s] hash mismatch", tc.Name)
		}
		key := ed25519.NewKeyFromSeed(mustHex(t, tc.SignerSeed))
		rec, err := Sign(entry, key)
		if err != nil || hex.EncodeToString(rec.Signature) != tc.Signature {
			t.Fatalf("entry[%s] Sign mismatch: err=%v", tc.Name, err)
		}
	}
}

func verifySASAndJoinPayloadVectors(t *testing.T, v vectorFile) {
	t.Helper()
	for _, tc := range v.SAS {
		commit, err := Commit(mustHex(t, tc.NonceA))
		if err != nil || hex.EncodeToString(commit[:]) != tc.CommitA {
			t.Fatalf("sas[%s] Commit mismatch: err=%v", tc.Name, err)
		}
		if !VerifyCommit(commit[:], mustHex(t, tc.NonceA)) {
			t.Fatalf("sas[%s] VerifyCommit false", tc.Name)
		}
		code, err := SAS(tc.RequestID, mustHex(t, tc.ApproverSigningPub), mustHex(t, tc.RequesterSigningPub), mustHex(t, tc.RequesterSealingPub), mustHex(t, tc.NonceA), mustHex(t, tc.NonceB))
		if err != nil || code != tc.Code {
			t.Fatalf("sas[%s] = (%q, %v), want %q", tc.Name, code, err, tc.Code)
		}
	}
	for _, tc := range v.JoinPayloads {
		p := JoinPayload{
			Version:    tc.Payload.Version,
			RequestID:  tc.Payload.RequestID,
			DeviceKind: tc.Payload.DeviceKind,
			SigningPub: mustHex(t, tc.Payload.SigningPub),
			SealingPub: mustHex(t, tc.Payload.SealingPub),
			Label:      tc.Payload.Label,
		}
		enc, err := EncodeJoinPayload(p)
		if err != nil || enc != tc.Encoded {
			t.Fatalf("joinPayload[%s] encode = (%q, %v), want %q", tc.Name, enc, err, tc.Encoded)
		}
		dec, err := DecodeJoinPayload(tc.Encoded)
		if err != nil || !reflect.DeepEqual(dec, p) {
			t.Fatalf("joinPayload[%s] decode mismatch: got %+v err %v", tc.Name, dec, err)
		}
	}
}

func verifyChainCaseVectors(t *testing.T, v vectorFile) {
	t.Helper()
	errByCode := map[string]error{
		"empty_chain":             ErrEmptyChain,
		"invalid_entry":           ErrInvalidEntry,
		"wrong_user_scope":        ErrWrongUserScope,
		"bad_sequence":            ErrBadSequence,
		"bad_prev_hash":           ErrBadPrevHash,
		"bad_signature":           ErrBadSignature,
		"invalid_genesis":         ErrInvalidGenesis,
		"unauthorized_signer":     ErrUnauthorizedSigner,
		"signer_revoked":          ErrSignerRevoked,
		"recovery_not_allowed":    ErrRecoveryNotAllowed,
		"no_recovery_key":         ErrNoRecoveryKey,
		"device_id_mismatch":      ErrDeviceIDMismatch,
		"duplicate_device":        ErrDuplicateDevice,
		"duplicate_cloud_id":      ErrDuplicateCloudID,
		"device_not_found":        ErrDeviceNotFound,
		"already_revoked":         ErrAlreadyRevoked,
		"rollback":                ErrRollback,
		"sealing_key_already_set": ErrSealingKeyAlreadySet,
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

			roster, err := Verify(tc.UserScope, records, pinned)
			if tc.ExpectValid {
				if err != nil {
					t.Fatalf("Verify(%s) unexpected error: %v", tc.Name, err)
				}
				assertExpectedRoster(t, roster, tc)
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

func assertExpectedRoster(t *testing.T, roster *Roster, tc verifyCaseVector) {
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
	var gotActive, gotRevoked, gotPending []string
	for _, d := range roster.Devices() {
		switch {
		case d.Active:
			gotActive = append(gotActive, d.ID)
		case d.Pending:
			gotPending = append(gotPending, d.ID)
		default:
			gotRevoked = append(gotRevoked, d.ID)
		}
	}
	if !reflect.DeepEqual(gotPending, tc.ExpectedPendingIDs) {
		t.Fatalf("pending IDs = %v, want %v", gotPending, tc.ExpectedPendingIDs)
	}
	if !reflect.DeepEqual(gotActive, tc.ExpectedActiveIDs) {
		t.Fatalf("active IDs = %v, want %v", gotActive, tc.ExpectedActiveIDs)
	}
	if !reflect.DeepEqual(gotRevoked, tc.ExpectedRevokedIDs) {
		t.Fatalf("revoked IDs = %v, want %v", gotRevoked, tc.ExpectedRevokedIDs)
	}
	if hex.EncodeToString(roster.RecoveryKey()) != tc.ExpectedRecoveryPub {
		t.Fatalf("recoveryPub = %x, want %s", roster.RecoveryKey(), tc.ExpectedRecoveryPub)
	}
	byID := make(map[string]Device)
	for _, d := range roster.Devices() {
		byID[d.ID] = d
	}
	for _, want := range tc.ExpectedSealing {
		got, ok := byID[want.DeviceID]
		if !ok || got.AddedSeq != want.AddedSeq || hex.EncodeToString(got.SealingPub) != want.SealingPub {
			t.Fatalf("device %s = (present %v, addedSeq %d, sealing %x), want (addedSeq %d, sealing %s)", want.DeviceID, ok, got.AddedSeq, got.SealingPub, want.AddedSeq, want.SealingPub)
		}
	}
}

func generateVectors(t *testing.T) vectorFile {
	t.Helper()
	h := hex.EncodeToString

	daemonSeed := bytes.Repeat([]byte{0x11}, ed25519.SeedSize)
	daemonPriv := ed25519.NewKeyFromSeed(daemonSeed)
	daemonPub := daemonPriv.Public().(ed25519.PublicKey)
	daemonID, _ := DeviceID(daemonPub)
	daemonSeal := deterministicX25519Pub(t, 0x1a)
	daemonSealOther := deterministicX25519Pub(t, 0x1b)

	browserSeed := bytes.Repeat([]byte{0x22}, ed25519.SeedSize)
	browserPriv := ed25519.NewKeyFromSeed(browserSeed)
	browserPub := browserPriv.Public().(ed25519.PublicKey)
	browserID, _ := DeviceID(browserPub)
	browserSeal := deterministicX25519Pub(t, 0x2a)

	legacySeal := deterministicX25519Pub(t, 0x3a)
	legacyID, _ := LegacyDeviceID(legacySeal)

	cliSeed := bytes.Repeat([]byte{0x44}, ed25519.SeedSize)
	cliPriv := ed25519.NewKeyFromSeed(cliSeed)
	cliPub := cliPriv.Public().(ed25519.PublicKey)
	cliID, _ := DeviceID(cliPub)

	macSeed := bytes.Repeat([]byte{0x55}, ed25519.SeedSize)
	macPriv := ed25519.NewKeyFromSeed(macSeed)
	macPub := macPriv.Public().(ed25519.PublicKey)
	macID, _ := DeviceID(macPub)

	gatewaySeed := bytes.Repeat([]byte{0x77}, ed25519.SeedSize)
	gatewayPriv := ed25519.NewKeyFromSeed(gatewaySeed)
	gatewayPub := gatewayPriv.Public().(ed25519.PublicKey)
	gatewayID, _ := DeviceID(gatewayPub)
	gatewaySeal := deterministicX25519Pub(t, 0x7a)

	recoverySeed := bytes.Repeat([]byte{0x66}, ed25519.SeedSize)
	recoveryPriv := ed25519.NewKeyFromSeed(recoverySeed)
	recoveryPub := recoveryPriv.Public().(ed25519.PublicKey)

	resetSeed := bytes.Repeat([]byte{0x88}, ed25519.SeedSize)
	resetPriv := ed25519.NewKeyFromSeed(resetSeed)
	resetPub := resetPriv.Public().(ed25519.PublicKey)
	resetID, _ := DeviceID(resetPub)
	resetSeal := deterministicX25519Pub(t, 0x8a)

	epochDaemonSeed := bytes.Repeat([]byte{0xaa}, ed25519.SeedSize)
	epochDaemonPriv := ed25519.NewKeyFromSeed(epochDaemonSeed)
	epochDaemonPub := epochDaemonPriv.Public().(ed25519.PublicKey)
	epochDaemonID, _ := DeviceID(epochDaemonPub)

	attackerSeed := bytes.Repeat([]byte{0x99}, ed25519.SeedSize)
	attackerPriv := ed25519.NewKeyFromSeed(attackerSeed)
	attackerPub := attackerPriv.Public().(ed25519.PublicKey)
	attackerID, _ := DeviceID(attackerPub)

	fpSigning, _ := Fingerprint(daemonPub, nil)
	fpSealing, _ := Fingerprint(nil, legacySeal)
	fpBoth, _ := Fingerprint(browserPub, browserSeal)

	const scope = "user_vec_01"
	type builtEntry struct {
		name  string
		entry Entry
		seed  []byte
		rec   Record
		hash  [32]byte
	}
	var built []builtEntry
	addEntry := func(name string, e Entry, seed []byte, priv ed25519.PrivateKey) {
		e.Version = EntryVersion
		e.UserScope = scope
		if len(built) > 0 {
			prev := built[len(built)-1]
			e.Seq = prev.entry.Seq + 1
			e.PrevHash = prev.hash[:]
		}
		rec, err := Sign(e, priv)
		if err != nil {
			t.Fatalf("Sign %s: %v", name, err)
		}
		built = append(built, builtEntry{name: name, entry: e, seed: seed, rec: rec, hash: EntryHash(rec.Entry)})
	}

	addEntry("genesis_daemon", Entry{
		Kind:       KindGenesis,
		DeviceID:   daemonID,
		DeviceKind: DeviceKindDaemon,
		Label:      "Work MacBook",
		SigningPub: daemonPub,
		CloudID:    "dmn_vec_01",
		CreatedAt:  1700000000000,
		Signer:     daemonID,
	}, daemonSeed, daemonPriv)

	addEntry("add_browser", Entry{
		Kind:       KindAdd,
		DeviceID:   browserID,
		DeviceKind: DeviceKindBrowser,
		Label:      "Chrome on MacBook",
		SigningPub: browserPub,
		SealingPub: browserSeal,
		CloudID:    "vwr_vec_01",
		CreatedAt:  1700000001000,
		Signer:     daemonID,
	}, daemonSeed, daemonPriv)

	addEntry("add_legacy_browser", Entry{
		Kind:       KindAdd,
		DeviceID:   legacyID,
		DeviceKind: DeviceKindBrowser,
		Label:      "Legacy Safari",
		SealingPub: legacySeal,
		CloudID:    "vwr_vec_legacy",
		CreatedAt:  1700000002000,
		Signer:     browserID,
	}, browserSeed, browserPriv)

	addEntry("set_recovery", Entry{
		Kind:        KindSetRecovery,
		RecoveryPub: recoveryPub,
		CreatedAt:   1700000003000,
		Signer:      daemonID,
	}, daemonSeed, daemonPriv)

	addEntry("revoke_browser", Entry{
		Kind:      KindRevoke,
		DeviceID:  browserID,
		CreatedAt: 1700000004000,
		Signer:    daemonID,
	}, daemonSeed, daemonPriv)

	addEntry("add_cli_via_recovery", Entry{
		Kind:       KindAdd,
		DeviceID:   cliID,
		DeviceKind: DeviceKindCLI,
		Label:      "Recovery CLI",
		SigningPub: cliPub,
		CreatedAt:  1700000005000,
		Signer:     RecoverySigner,
	}, recoverySeed, recoveryPriv)

	addEntry("add_mac", Entry{
		Kind:       KindAdd,
		DeviceID:   macID,
		DeviceKind: DeviceKindMac,
		Label:      "Bossanova Mac",
		SigningPub: macPub,
		CreatedAt:  1700000006000,
		Signer:     cliID,
	}, cliSeed, cliPriv)

	addEntry("add_hosted_service", Entry{
		Kind:       KindAdd,
		DeviceID:   gatewayID,
		DeviceKind: DeviceKindHostedService,
		Label:      "Bossanova hosted MCP gateway",
		SigningPub: gatewayPub,
		SealingPub: gatewaySeal,
		CreatedAt:  1700000007000,
		Signer:     daemonID,
	}, daemonSeed, daemonPriv)

	addEntry("set_sealing_daemon", Entry{
		Kind:       KindSetSealing,
		DeviceID:   daemonID,
		SealingPub: daemonSeal,
		CreatedAt:  1700000008000,
		Signer:     daemonID,
	}, daemonSeed, daemonPriv)
	lifecycleCount := len(built)

	addEntry("reset_browser", Entry{
		Kind:       KindReset,
		DeviceID:   resetID,
		DeviceKind: DeviceKindBrowser,
		Label:      "Firefox after reset",
		SigningPub: resetPub,
		SealingPub: resetSeal,
		CloudID:    "vwr_vec_reset",
		CreatedAt:  1700000008000,
		Signer:     resetID,
	}, resetSeed, resetPriv)

	addEntry("add_daemon_after_reset", Entry{
		Kind:       KindAdd,
		DeviceID:   epochDaemonID,
		DeviceKind: DeviceKindDaemon,
		Label:      "New laptop",
		SigningPub: epochDaemonPub,
		CloudID:    "dmn_vec_epoch",
		CreatedAt:  1700000009000,
		Signer:     resetID,
	}, resetSeed, resetPriv)

	toRecordVectors := func(recs []Record) []recordVector {
		out := make([]recordVector, 0, len(recs))
		for _, r := range recs {
			out = append(out, recordVector{Entry: h(r.Entry), Signature: h(r.Signature)})
		}
		return out
	}

	entryVectors := make([]entryVector, 0, len(built))
	fullRecords := make([]Record, 0, len(built))
	resetRecords := make([]Record, 0, len(built))
	for i, be := range built {
		if i < lifecycleCount {
			fullRecords = append(fullRecords, be.rec)
		}
		resetRecords = append(resetRecords, be.rec)
		entryVectors = append(entryVectors, entryVector{
			Name: be.name,
			Entry: entryFieldsVector{
				Version:     be.entry.Version,
				UserScope:   be.entry.UserScope,
				Seq:         be.entry.Seq,
				PrevHash:    h(be.entry.PrevHash),
				Kind:        be.entry.Kind,
				DeviceID:    be.entry.DeviceID,
				DeviceKind:  be.entry.DeviceKind,
				Label:       be.entry.Label,
				SigningPub:  h(be.entry.SigningPub),
				SealingPub:  h(be.entry.SealingPub),
				CloudID:     be.entry.CloudID,
				RecoveryPub: h(be.entry.RecoveryPub),
				CreatedAt:   be.entry.CreatedAt,
				Signer:      be.entry.Signer,
			},
			SignerSeed: h(be.seed),
			Canonical:  h(be.rec.Entry),
			EntryHash:  h(be.hash[:]),
			Signature:  h(be.rec.Signature),
		})
	}

	nonceA := bytes.Repeat([]byte{0xa1}, NonceSize)
	nonceB := bytes.Repeat([]byte{0xb2}, NonceSize)
	commitA, _ := Commit(nonceA)
	sasCode, _ := SAS("req_vec_01", daemonPub, browserPub, browserSeal, nonceA, nonceB)
	sasCLICode, _ := SAS("req_vec_02", daemonPub, cliPub, nil, nonceA, nonceB)
	sasPaddedCode, _ := SAS("req_vec_pad_47", daemonPub, browserPub, browserSeal, nonceA, nonceB)

	jpBrowser := JoinPayload{
		Version:    JoinPayloadVersion,
		RequestID:  "req_vec_01",
		DeviceKind: DeviceKindBrowser,
		SigningPub: browserPub,
		SealingPub: browserSeal,
		Label:      "Chrome on MacBook",
	}
	jpBrowserEnc, _ := EncodeJoinPayload(jpBrowser)
	jpCLI := JoinPayload{
		Version:    JoinPayloadVersion,
		RequestID:  "req_vec_02",
		DeviceKind: DeviceKindCLI,
		SigningPub: cliPub,
		Label:      "boss cli",
	}
	jpCLIEnc, _ := EncodeJoinPayload(jpCLI)
	jpHostedService := JoinPayload{
		Version:    JoinPayloadVersion,
		RequestID:  "req_vec_03",
		DeviceKind: DeviceKindHostedService,
		SigningPub: gatewayPub,
		SealingPub: gatewaySeal,
		Label:      "Bossanova hosted MCP gateway",
	}
	jpHostedServiceEnc, _ := EncodeJoinPayload(jpHostedService)

	revokeLastSelfRec, _ := Sign(Entry{
		Version:   EntryVersion,
		UserScope: scope,
		Seq:       1,
		PrevHash:  built[0].hash[:],
		Kind:      KindRevoke,
		DeviceID:  daemonID,
		CreatedAt: 1700000001000,
		Signer:    daemonID,
	}, daemonPriv)
	revokeLastHead := EntryHash(revokeLastSelfRec.Entry)

	injectedRec, _ := Sign(Entry{
		Version:    EntryVersion,
		UserScope:  scope,
		Seq:        1,
		PrevHash:   built[0].hash[:],
		Kind:       KindAdd,
		DeviceID:   cliID,
		DeviceKind: DeviceKindCLI,
		Label:      "Injected",
		SigningPub: cliPub,
		CreatedAt:  1700000001000,
		Signer:     attackerID,
	}, attackerPriv)

	alteredEntry := append([]byte(nil), built[1].rec.Entry...)
	labelPos := bytes.Index(alteredEntry, []byte("Chrome"))
	alteredEntry[labelPos] ^= 0x01

	revokedSignerRec, _ := Sign(Entry{
		Version:    EntryVersion,
		UserScope:  scope,
		Seq:        5,
		PrevHash:   built[4].hash[:],
		Kind:       KindAdd,
		DeviceID:   cliID,
		DeviceKind: DeviceKindCLI,
		SigningPub: cliPub,
		CreatedAt:  1700000005000,
		Signer:     browserID,
	}, browserPriv)

	mismatchStdRec, _ := Sign(Entry{
		Version:    EntryVersion,
		UserScope:  scope,
		Seq:        1,
		PrevHash:   built[0].hash[:],
		Kind:       KindAdd,
		DeviceID:   browserID,
		DeviceKind: DeviceKindCLI,
		SigningPub: cliPub,
		CreatedAt:  1700000001000,
		Signer:     daemonID,
	}, daemonPriv)

	mismatchLegacyRec, _ := Sign(Entry{
		Version:    EntryVersion,
		UserScope:  scope,
		Seq:        1,
		PrevHash:   built[0].hash[:],
		Kind:       KindAdd,
		DeviceID:   browserID,
		DeviceKind: DeviceKindBrowser,
		SealingPub: legacySeal,
		CreatedAt:  1700000001000,
		Signer:     daemonID,
	}, daemonPriv)

	recoveryRevokeRec, _ := Sign(Entry{
		Version:   EntryVersion,
		UserScope: scope,
		Seq:       4,
		PrevHash:  built[3].hash[:],
		Kind:      KindRevoke,
		DeviceID:  browserID,
		CreatedAt: 1700000004000,
		Signer:    RecoverySigner,
	}, recoveryPriv)

	forkRec, _ := Sign(Entry{
		Version:    EntryVersion,
		UserScope:  scope,
		Seq:        1,
		PrevHash:   built[0].hash[:],
		Kind:       KindAdd,
		DeviceID:   cliID,
		DeviceKind: DeviceKindCLI,
		Label:      "Forked CLI",
		SigningPub: cliPub,
		CreatedAt:  1700000001500,
		Signer:     daemonID,
	}, daemonPriv)

	signAt := func(prev [32]byte, seq uint64, e Entry, priv ed25519.PrivateKey) (Record, [32]byte) {
		e.Version = EntryVersion
		e.UserScope = scope
		e.Seq = seq
		e.PrevHash = prev[:]
		rec, err := Sign(e, priv)
		if err != nil {
			t.Fatalf("Sign seq %d: %v", seq, err)
		}
		return rec, EntryHash(rec.Entry)
	}
	setSealing := func(subject, signer string, seal []byte, createdAt uint64) Entry {
		return Entry{Kind: KindSetSealing, DeviceID: subject, SealingPub: seal, CreatedAt: createdAt, Signer: signer}
	}

	rootSealRec, rootSealHash := signAt(built[0].hash, 1, setSealing(daemonID, daemonID, daemonSeal, 1700000001000), daemonPriv)
	secondSealRec, _ := signAt(rootSealHash, 2, setSealing(daemonID, daemonID, daemonSealOther, 1700000002000), daemonPriv)
	existingSealRec, _ := signAt(built[1].hash, 2, setSealing(browserID, browserID, daemonSealOther, 1700000002000), browserPriv)
	otherSignerSealRec, _ := signAt(built[1].hash, 2, setSealing(daemonID, browserID, daemonSeal, 1700000002000), browserPriv)
	recoverySealRec, _ := signAt(built[3].hash, 4, setSealing(daemonID, RecoverySigner, daemonSeal, 1700000004000), recoveryPriv)

	addCLIRec, addCLIHash := signAt(built[0].hash, 1, Entry{
		Kind:       KindAdd,
		DeviceID:   cliID,
		DeviceKind: DeviceKindCLI,
		Label:      "Old CLI",
		SigningPub: cliPub,
		CreatedAt:  1700000001000,
		Signer:     daemonID,
	}, daemonPriv)
	revokeCLIRec, revokeCLIHash := signAt(addCLIHash, 2, Entry{Kind: KindRevoke, DeviceID: cliID, CreatedAt: 1700000002000, Signer: daemonID}, daemonPriv)
	revokedSealRec, _ := signAt(revokeCLIHash, 3, setSealing(cliID, cliID, daemonSeal, 1700000003000), cliPriv)

	shortSealEntry := setSealing(daemonID, daemonID, daemonSeal[:SealingKeySize-1], 1700000001000)
	shortSealEntry.Version = EntryVersion
	shortSealEntry.UserScope = scope
	shortSealEntry.Seq = 1
	shortSealEntry.PrevHash = built[0].hash[:]
	shortSealRaw := encodeFields(shortSealEntry)
	shortSealRec := Record{Entry: shortSealRaw, Signature: ed25519.Sign(daemonPriv, shortSealRaw)}
	resetHead := built[lifecycleCount].hash
	lastHead := built[len(built)-1].hash
	preResetHead := built[lifecycleCount-1].hash
	oldDeviceIDs := []string{daemonID, browserID, legacyID, cliID, macID, gatewayID}
	resetBase := Entry{
		Version:    EntryVersion,
		UserScope:  scope,
		Seq:        uint64(lifecycleCount),
		PrevHash:   preResetHead[:],
		Kind:       KindReset,
		DeviceID:   resetID,
		DeviceKind: DeviceKindBrowser,
		SigningPub: resetPub,
		SealingPub: resetSeal,
		CreatedAt:  1700000008000,
		Signer:     resetID,
	}
	resetWithRecovery := resetBase
	resetWithRecovery.RecoveryPub = recoveryPub
	resetWithRecoveryRec := signUnchecked(resetWithRecovery, resetPriv)
	resetOtherSigner := resetBase
	resetOtherSigner.Signer = daemonID
	resetOtherSignerRec := signUnchecked(resetOtherSigner, daemonPriv)
	resetGenesis := resetBase
	resetGenesis.Seq = 0
	resetGenesis.PrevHash = nil
	resetGenesisRec := signUnchecked(resetGenesis, resetPriv)
	recoveryAfterResetRec, _ := Sign(Entry{
		Version:    EntryVersion,
		UserScope:  scope,
		Seq:        uint64(lifecycleCount) + 1,
		PrevHash:   resetHead[:],
		Kind:       KindAdd,
		DeviceID:   epochDaemonID,
		DeviceKind: DeviceKindDaemon,
		SigningPub: epochDaemonPub,
		CreatedAt:  1700000009000,
		Signer:     RecoverySigner,
	}, recoveryPriv)
	withResets := func(recs ...Record) []Record {
		return append(append([]Record(nil), fullRecords...), recs...)
	}

	verifyCases := []verifyCaseVector{
		{
			Name:                "valid_full_lifecycle",
			UserScope:           scope,
			Records:             toRecordVectors(fullRecords),
			Pinned:              &headVector{Seq: 1, Hash: h(built[1].hash[:])},
			ExpectValid:         true,
			ExpectedHead:        &headVector{Seq: 8, Hash: h(built[8].hash[:])},
			ExpectedActiveIDs:   []string{daemonID, legacyID, cliID, macID, gatewayID},
			ExpectedRevokedIDs:  []string{browserID},
			ExpectedRecoveryPub: h(recoveryPub),
			ExpectedSealing: []sealingVector{
				{DeviceID: daemonID, AddedSeq: 0, SealingPub: h(daemonSeal)},
				{DeviceID: cliID, AddedSeq: 5, SealingPub: ""},
				{DeviceID: gatewayID, AddedSeq: 7, SealingPub: h(gatewaySeal)},
			},
		},
		{
			Name:               "valid_revoke_last_active_device",
			UserScope:          scope,
			Records:            toRecordVectors([]Record{built[0].rec, revokeLastSelfRec}),
			ExpectValid:        true,
			ExpectedHead:       &headVector{Seq: 1, Hash: h(revokeLastHead[:])},
			ExpectedRevokedIDs: []string{daemonID},
		},
		{
			Name:        "reject_injected_entry",
			UserScope:   scope,
			Records:     toRecordVectors([]Record{built[0].rec, injectedRec}),
			ExpectValid: false,
			ExpectError: "unauthorized_signer",
		},
		{
			Name:        "reject_altered_byte",
			UserScope:   scope,
			Records:     toRecordVectors([]Record{built[0].rec, {Entry: alteredEntry, Signature: built[1].rec.Signature}}),
			ExpectValid: false,
			ExpectError: "bad_signature",
		},
		{
			Name:        "reject_reordered_entries",
			UserScope:   scope,
			Records:     toRecordVectors([]Record{built[0].rec, built[2].rec, built[1].rec}),
			ExpectValid: false,
			ExpectError: "bad_sequence",
		},
		{
			Name:        "reject_signer_revoked_earlier",
			UserScope:   scope,
			Records:     toRecordVectors([]Record{built[0].rec, built[1].rec, built[2].rec, built[3].rec, built[4].rec, revokedSignerRec}),
			ExpectValid: false,
			ExpectError: "signer_revoked",
		},
		{
			Name:        "reject_device_id_mismatch_standard",
			UserScope:   scope,
			Records:     toRecordVectors([]Record{built[0].rec, mismatchStdRec}),
			ExpectValid: false,
			ExpectError: "device_id_mismatch",
		},
		{
			Name:        "reject_device_id_mismatch_legacy",
			UserScope:   scope,
			Records:     toRecordVectors([]Record{built[0].rec, mismatchLegacyRec}),
			ExpectValid: false,
			ExpectError: "device_id_mismatch",
		},
		{
			Name:        "reject_recovery_signed_revoke",
			UserScope:   scope,
			Records:     toRecordVectors([]Record{built[0].rec, built[1].rec, built[2].rec, built[3].rec, recoveryRevokeRec}),
			ExpectValid: false,
			ExpectError: "recovery_not_allowed",
		},
		{
			Name:        "reject_wrong_user_scope",
			UserScope:   "user_vec_other",
			Records:     toRecordVectors([]Record{built[0].rec, built[1].rec}),
			ExpectValid: false,
			ExpectError: "wrong_user_scope",
		},
		{
			Name:        "reject_rollback_below_pinned_head",
			UserScope:   scope,
			Records:     toRecordVectors([]Record{built[0].rec}),
			Pinned:      &headVector{Seq: 1, Hash: h(built[1].hash[:])},
			ExpectValid: false,
			ExpectError: "rollback",
		},
		{
			Name:                "valid_reset_trusted_without_pin",
			UserScope:           scope,
			Records:             toRecordVectors(resetRecords),
			ExpectValid:         true,
			ExpectedHead:        &headVector{Seq: uint64(len(built) - 1), Hash: h(lastHead[:])},
			ExpectedTrustedHead: &headVector{Seq: uint64(len(built) - 1), Hash: h(lastHead[:])},
			ExpectedActiveIDs:   []string{resetID, epochDaemonID},
			ExpectedRevokedIDs:  oldDeviceIDs,
		},
		{
			Name:                "valid_reset_pending_with_pre_reset_pin",
			UserScope:           scope,
			Records:             toRecordVectors(resetRecords),
			Pinned:              &headVector{Seq: uint64(lifecycleCount - 1), Hash: h(preResetHead[:])},
			ExpectValid:         true,
			ExpectedHead:        &headVector{Seq: uint64(len(built) - 1), Hash: h(lastHead[:])},
			ExpectedTrustedHead: &headVector{Seq: uint64(lifecycleCount - 1), Hash: h(preResetHead[:])},
			ExpectedRevokedIDs:  oldDeviceIDs,
			ExpectedPendingIDs:  []string{resetID, epochDaemonID},
		},
		{
			Name:                "valid_reset_trusted_with_pin_at_reset",
			UserScope:           scope,
			Records:             toRecordVectors(resetRecords),
			Pinned:              &headVector{Seq: uint64(lifecycleCount), Hash: h(resetHead[:])},
			ExpectValid:         true,
			ExpectedHead:        &headVector{Seq: uint64(len(built) - 1), Hash: h(lastHead[:])},
			ExpectedTrustedHead: &headVector{Seq: uint64(len(built) - 1), Hash: h(lastHead[:])},
			ExpectedActiveIDs:   []string{resetID, epochDaemonID},
			ExpectedRevokedIDs:  oldDeviceIDs,
		},
		{
			Name:        "reject_reset_with_recovery_pub",
			UserScope:   scope,
			Records:     toRecordVectors(withResets(resetWithRecoveryRec)),
			ExpectValid: false,
			ExpectError: "invalid_entry",
		},
		{
			Name:        "reject_reset_signed_by_other_device",
			UserScope:   scope,
			Records:     toRecordVectors(withResets(resetOtherSignerRec)),
			ExpectValid: false,
			ExpectError: "invalid_entry",
		},
		{
			Name:        "reject_reset_at_seq_zero",
			UserScope:   scope,
			Records:     toRecordVectors([]Record{resetGenesisRec}),
			ExpectValid: false,
			ExpectError: "invalid_entry",
		},
		{
			Name:        "reject_recovery_add_after_reset",
			UserScope:   scope,
			Records:     toRecordVectors(withResets(built[lifecycleCount].rec, recoveryAfterResetRec)),
			ExpectValid: false,
			ExpectError: "no_recovery_key",
		},
		{
			Name:        "reject_fork_at_pinned_head",
			UserScope:   scope,
			Records:     toRecordVectors([]Record{built[0].rec, forkRec}),
			Pinned:      &headVector{Seq: 1, Hash: h(built[1].hash[:])},
			ExpectValid: false,
			ExpectError: "rollback",
		},
		{
			Name:              "valid_set_sealing_root_daemon",
			UserScope:         scope,
			Records:           toRecordVectors([]Record{built[0].rec, rootSealRec}),
			ExpectValid:       true,
			ExpectedHead:      &headVector{Seq: 1, Hash: h(rootSealHash[:])},
			ExpectedActiveIDs: []string{daemonID},
			ExpectedSealing:   []sealingVector{{DeviceID: daemonID, AddedSeq: 0, SealingPub: h(daemonSeal)}},
		},
		{
			Name:        "reject_set_sealing_second_set",
			UserScope:   scope,
			Records:     toRecordVectors([]Record{built[0].rec, rootSealRec, secondSealRec}),
			ExpectValid: false,
			ExpectError: "sealing_key_already_set",
		},
		{
			Name:        "reject_set_sealing_device_with_key",
			UserScope:   scope,
			Records:     toRecordVectors([]Record{built[0].rec, built[1].rec, existingSealRec}),
			ExpectValid: false,
			ExpectError: "sealing_key_already_set",
		},
		{
			Name:        "reject_set_sealing_signed_by_other_device",
			UserScope:   scope,
			Records:     toRecordVectors([]Record{built[0].rec, built[1].rec, otherSignerSealRec}),
			ExpectValid: false,
			ExpectError: "unauthorized_signer",
		},
		{
			Name:        "reject_set_sealing_signed_by_recovery",
			UserScope:   scope,
			Records:     toRecordVectors([]Record{built[0].rec, built[1].rec, built[2].rec, built[3].rec, recoverySealRec}),
			ExpectValid: false,
			ExpectError: "recovery_not_allowed",
		},
		{
			Name:        "reject_set_sealing_revoked_device",
			UserScope:   scope,
			Records:     toRecordVectors([]Record{built[0].rec, addCLIRec, revokeCLIRec, revokedSealRec}),
			ExpectValid: false,
			ExpectError: "signer_revoked",
		},
		{
			Name:        "reject_set_sealing_wrong_key_length",
			UserScope:   scope,
			Records:     toRecordVectors([]Record{built[0].rec, shortSealRec}),
			ExpectValid: false,
			ExpectError: "invalid_entry",
		},
	}

	return vectorFile{
		Version:  1,
		Encoding: "All byte fields are lowercase hex. Lengths are uint32 big-endian; seq and createdAt are uint64 big-endian. Join payloads are unpadded base64url (RFC 4648). Domains terminate with NUL (0x00).",
		DeviceIDs: []deviceIDVector{
			{Name: "daemon_signing", SigningPub: h(daemonPub), DeviceID: daemonID},
			{Name: "browser_signing", SigningPub: h(browserPub), DeviceID: browserID},
		},
		LegacyDeviceIDs: []legacyDeviceIDVector{
			{Name: "legacy_browser", SealingPub: h(legacySeal), DeviceID: legacyID},
		},
		Fingerprints: []fingerprintVector{
			{Name: "signing_only", SigningPub: h(daemonPub), SealingPub: "", Fingerprint: fpSigning},
			{Name: "sealing_only", SigningPub: "", SealingPub: h(legacySeal), Fingerprint: fpSealing},
			{Name: "both_keys", SigningPub: h(browserPub), SealingPub: h(browserSeal), Fingerprint: fpBoth},
		},
		Entries: entryVectors,
		SAS: []sasVector{
			{
				Name:                "browser_join_daemon",
				RequestID:           "req_vec_01",
				ApproverSigningPub:  h(daemonPub),
				RequesterSigningPub: h(browserPub),
				RequesterSealingPub: h(browserSeal),
				NonceA:              h(nonceA),
				NonceB:              h(nonceB),
				CommitA:             h(commitA[:]),
				Code:                sasCode,
			},
			{
				Name:                "cli_join_daemon",
				RequestID:           "req_vec_02",
				ApproverSigningPub:  h(daemonPub),
				RequesterSigningPub: h(cliPub),
				RequesterSealingPub: "",
				NonceA:              h(nonceA),
				NonceB:              h(nonceB),
				CommitA:             h(commitA[:]),
				Code:                sasCLICode,
			},
			{
				Name:                "leading_zero_code",
				RequestID:           "req_vec_pad_47",
				ApproverSigningPub:  h(daemonPub),
				RequesterSigningPub: h(browserPub),
				RequesterSealingPub: h(browserSeal),
				NonceA:              h(nonceA),
				NonceB:              h(nonceB),
				CommitA:             h(commitA[:]),
				Code:                sasPaddedCode,
			},
		},
		JoinPayloads: []joinPayloadVector{
			{
				Name: "browser_with_sealing",
				Payload: joinPayloadFieldsVector{
					Version:    jpBrowser.Version,
					RequestID:  jpBrowser.RequestID,
					DeviceKind: jpBrowser.DeviceKind,
					SigningPub: h(jpBrowser.SigningPub),
					SealingPub: h(jpBrowser.SealingPub),
					Label:      jpBrowser.Label,
				},
				Encoded: jpBrowserEnc,
			},
			{
				Name: "cli_signing_only",
				Payload: joinPayloadFieldsVector{
					Version:    jpCLI.Version,
					RequestID:  jpCLI.RequestID,
					DeviceKind: jpCLI.DeviceKind,
					SigningPub: h(jpCLI.SigningPub),
					SealingPub: "",
					Label:      jpCLI.Label,
				},
				Encoded: jpCLIEnc,
			},
			{
				Name: "hosted_service_with_sealing",
				Payload: joinPayloadFieldsVector{
					Version:    jpHostedService.Version,
					RequestID:  jpHostedService.RequestID,
					DeviceKind: jpHostedService.DeviceKind,
					SigningPub: h(jpHostedService.SigningPub),
					SealingPub: h(jpHostedService.SealingPub),
					Label:      jpHostedService.Label,
				},
				Encoded: jpHostedServiceEnc,
			},
		},
		VerifyCases: verifyCases,
	}
}

func TestSetSealingVectors_DeviceRoster_AC301401(t *testing.T) {
	data, err := os.ReadFile("testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectorFile
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	var cases []verifyCaseVector
	for _, tc := range v.VerifyCases {
		if strings.Contains(tc.Name, "set_sealing") || len(tc.ExpectedSealing) > 0 {
			cases = append(cases, tc)
		}
	}
	if len(cases) < 8 {
		t.Fatalf("found %d set_sealing verify cases, want the accept case, the lifecycle and six rejects", len(cases))
	}
	verifyChainCaseVectors(t, vectorFile{VerifyCases: cases})
}

// signUnchecked frames and signs an entry without validating it, so vectors
// can carry malformed entries every implementation must reject.
func signUnchecked(e Entry, key ed25519.PrivateKey) Record {
	raw := encodeFields(e)
	return Record{Entry: raw, Signature: ed25519.Sign(key, raw)}
}
