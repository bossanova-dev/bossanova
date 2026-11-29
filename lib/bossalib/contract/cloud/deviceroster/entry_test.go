package deviceroster

import (
	"bytes"
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"reflect"
	"testing"
)

func TestEntryEncodeDecodeRoundTrip(t *testing.T) {
	_, daemonPub := testSigningKey(0x01)
	daemonID, _ := DeviceID(daemonPub)
	_, browserPub := testSigningKey(0x02)
	browserID, _ := DeviceID(browserPub)
	browserSeal := testSealingKey(0x12)
	legacySeal := testSealingKey(0x13)
	legacyID, _ := LegacyDeviceID(legacySeal)
	_, recoveryPub := testSigningKey(0x09)
	prevHash := bytes.Repeat([]byte{0xab}, 32)

	cases := []struct {
		name  string
		entry Entry
	}{
		{
			name: "genesis",
			entry: Entry{
				Version:    EntryVersion,
				UserScope:  "user_1",
				Seq:        0,
				Kind:       KindGenesis,
				DeviceID:   daemonID,
				DeviceKind: DeviceKindDaemon,
				Label:      "MacBook Pro",
				SigningPub: daemonPub,
				CloudID:    "dmn_1",
				CreatedAt:  1700000000000,
				Signer:     daemonID,
			},
		},
		{
			name: "add_browser_both_keys",
			entry: Entry{
				Version:    EntryVersion,
				UserScope:  "user_1",
				Seq:        1,
				PrevHash:   prevHash,
				Kind:       KindAdd,
				DeviceID:   browserID,
				DeviceKind: DeviceKindBrowser,
				Label:      "Chrome",
				SigningPub: browserPub,
				SealingPub: browserSeal,
				CloudID:    "vwr_1",
				CreatedAt:  1700000001000,
				Signer:     daemonID,
			},
		},
		{
			name: "add_legacy_browser",
			entry: Entry{
				Version:    EntryVersion,
				UserScope:  "user_1",
				Seq:        2,
				PrevHash:   prevHash,
				Kind:       KindAdd,
				DeviceID:   legacyID,
				DeviceKind: DeviceKindBrowser,
				Label:      "Legacy Safari",
				SealingPub: legacySeal,
				CloudID:    "vwr_legacy",
				CreatedAt:  1700000002000,
				Signer:     daemonID,
			},
		},
		{
			name: "set_recovery",
			entry: Entry{
				Version:     EntryVersion,
				UserScope:   "user_1",
				Seq:         3,
				PrevHash:    prevHash,
				Kind:        KindSetRecovery,
				RecoveryPub: recoveryPub,
				CreatedAt:   1700000003000,
				Signer:      daemonID,
			},
		},
		{
			name: "revoke",
			entry: Entry{
				Version:   EntryVersion,
				UserScope: "user_1",
				Seq:       4,
				PrevHash:  prevHash,
				Kind:      KindRevoke,
				DeviceID:  browserID,
				CreatedAt: 1700000004000,
				Signer:    daemonID,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := Encode(tc.entry)
			if err != nil {
				t.Fatalf("Encode error = %v", err)
			}
			got, err := Decode(raw)
			if err != nil {
				t.Fatalf("Decode error = %v", err)
			}
			if !reflect.DeepEqual(got, tc.entry) {
				t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", got, tc.entry)
			}
			rawCopy := append([]byte(nil), raw...)
			for i := range raw {
				raw[i] ^= 0xff
			}
			reEncoded, err := Encode(got)
			if err != nil {
				t.Fatalf("re-Encode error = %v", err)
			}
			if !bytes.Equal(reEncoded, rawCopy) {
				t.Fatalf("Decode did not defensively copy slices")
			}
		})
	}
}

func TestEncodeDefaultsZeroVersionAndRejectsUnsupported(t *testing.T) {
	_, pub := testSigningKey(0x01)
	id, _ := DeviceID(pub)
	e := Entry{
		UserScope:  "user_1",
		Seq:        0,
		Kind:       KindGenesis,
		DeviceID:   id,
		DeviceKind: DeviceKindDaemon,
		SigningPub: pub,
		CreatedAt:  1,
		Signer:     id,
	}
	raw, err := Encode(e)
	if err != nil {
		t.Fatalf("Encode(Version=0) error = %v", err)
	}
	got, err := Decode(raw)
	if err != nil {
		t.Fatalf("Decode error = %v", err)
	}
	if got.Version != EntryVersion {
		t.Fatalf("got.Version = %d, want %d", got.Version, EntryVersion)
	}

	e.Version = 2
	if _, err := Encode(e); !errors.Is(err, ErrInvalidEntry) {
		t.Fatalf("Encode(Version=2) error = %v, want ErrInvalidEntry", err)
	}
}

func TestDecodeStrictRejectsWireCorruption(t *testing.T) {
	_, pub := testSigningKey(0x01)
	id, _ := DeviceID(pub)
	validRaw, err := Encode(Entry{
		Version:    EntryVersion,
		UserScope:  "user_1",
		Seq:        0,
		Kind:       KindGenesis,
		DeviceID:   id,
		DeviceKind: DeviceKindDaemon,
		Label:      "Mac",
		SigningPub: pub,
		CloudID:    "dmn_1",
		CreatedAt:  1700000000000,
		Signer:     id,
	})
	if err != nil {
		t.Fatalf("Encode error = %v", err)
	}

	badDomain := append([]byte("wrong domain\x00"), validRaw[len(DomainEntry):]...)
	trailing := append(append([]byte(nil), validRaw...), 0x00)
	truncatedLen := validRaw[:len(DomainEntry)+2]
	truncatedPayload := validRaw[:len(validRaw)-1]

	overflow := append([]byte(DomainEntry), 0xff, 0xff, 0xff, 0xff)

	var zero8 [8]byte
	wrongVersionLen := frame(DomainEntry, []byte{1, 1}, []byte("u"), zero8[:], nil, []byte("genesis"), []byte(id), []byte("daemon"), nil, pub, nil, nil, nil, zero8[:], []byte(id))
	wrongVersionVal := frame(DomainEntry, []byte{2}, []byte("u"), zero8[:], nil, []byte("genesis"), []byte(id), []byte("daemon"), nil, pub, nil, nil, nil, zero8[:], []byte(id))
	wrongSeqLen := frame(DomainEntry, []byte{1}, []byte("u"), []byte{0, 0, 0, 0}, nil, []byte("genesis"), []byte(id), []byte("daemon"), nil, pub, nil, nil, nil, zero8[:], []byte(id))
	wrongCreatedAtLen := frame(DomainEntry, []byte{1}, []byte("u"), zero8[:], nil, []byte("genesis"), []byte(id), []byte("daemon"), nil, pub, nil, nil, nil, []byte{1, 2}, []byte(id))
	invalidUTF8 := frame(DomainEntry, []byte{1}, []byte{0xff, 0xfe}, zero8[:], nil, []byte("genesis"), []byte(id), []byte("daemon"), nil, pub, nil, nil, nil, zero8[:], []byte(id))

	cases := []struct {
		name string
		raw  []byte
	}{
		{"empty", nil},
		{"bad_domain", badDomain},
		{"trailing_byte", trailing},
		{"truncated_len", truncatedLen},
		{"truncated_payload", truncatedPayload},
		{"u32_length_overflow", overflow},
		{"wrong_version_len", wrongVersionLen},
		{"wrong_version_val", wrongVersionVal},
		{"wrong_seq_len", wrongSeqLen},
		{"wrong_created_at_len", wrongCreatedAtLen},
		{"invalid_utf8_scope", invalidUTF8},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Decode(tc.raw); !errors.Is(err, ErrInvalidEntry) {
				t.Fatalf("Decode(%s) error = %v, want ErrInvalidEntry", tc.name, err)
			}
		})
	}
}

func TestValidateEntryRejectsDisallowedKindFields(t *testing.T) {
	_, pub := testSigningKey(0x01)
	id, _ := DeviceID(pub)
	seal := testSealingKey(0x02)
	prev := bytes.Repeat([]byte{0x55}, 32)
	var seq1 [8]byte
	binary.BigEndian.PutUint64(seq1[:], 1)

	cases := []struct {
		name  string
		entry Entry
	}{
		{
			name:  "empty_user_scope",
			entry: Entry{Version: 1, Seq: 0, Kind: KindGenesis, DeviceID: id, DeviceKind: DeviceKindDaemon, SigningPub: pub, Signer: id},
		},
		{
			name:  "empty_signer",
			entry: Entry{Version: 1, UserScope: "u", Seq: 0, Kind: KindGenesis, DeviceID: id, DeviceKind: DeviceKindDaemon, SigningPub: pub},
		},
		{
			name:  "unknown_kind",
			entry: Entry{Version: 1, UserScope: "u", Seq: 1, PrevHash: prev, Kind: EntryKind("upgrade"), DeviceID: id, Signer: id},
		},
		{
			name:  "genesis_nonzero_seq",
			entry: Entry{Version: 1, UserScope: "u", Seq: 1, PrevHash: prev, Kind: KindGenesis, DeviceID: id, DeviceKind: DeviceKindDaemon, SigningPub: pub, Signer: id},
		},
		{
			name:  "genesis_with_prev_hash",
			entry: Entry{Version: 1, UserScope: "u", Seq: 0, PrevHash: prev, Kind: KindGenesis, DeviceID: id, DeviceKind: DeviceKindDaemon, SigningPub: pub, Signer: id},
		},
		{
			name:  "genesis_without_signing_pub",
			entry: Entry{Version: 1, UserScope: "u", Seq: 0, Kind: KindGenesis, DeviceID: id, DeviceKind: DeviceKindBrowser, SealingPub: seal, Signer: id},
		},
		{
			name:  "genesis_with_recovery_pub",
			entry: Entry{Version: 1, UserScope: "u", Seq: 0, Kind: KindGenesis, DeviceID: id, DeviceKind: DeviceKindDaemon, SigningPub: pub, RecoveryPub: pub, Signer: id},
		},
		{
			name:  "add_seq_zero",
			entry: Entry{Version: 1, UserScope: "u", Seq: 0, Kind: KindAdd, DeviceID: id, DeviceKind: DeviceKindDaemon, SigningPub: pub, Signer: id},
		},
		{
			name:  "add_bad_prev_hash_len",
			entry: Entry{Version: 1, UserScope: "u", Seq: 1, PrevHash: []byte{1, 2}, Kind: KindAdd, DeviceID: id, DeviceKind: DeviceKindDaemon, SigningPub: pub, Signer: id},
		},
		{
			name:  "add_unknown_device_kind",
			entry: Entry{Version: 1, UserScope: "u", Seq: 1, PrevHash: prev, Kind: KindAdd, DeviceID: id, DeviceKind: DeviceKind("fridge"), SigningPub: pub, Signer: id},
		},
		{
			name:  "add_non_browser_legacy_sealing_only",
			entry: Entry{Version: 1, UserScope: "u", Seq: 1, PrevHash: prev, Kind: KindAdd, DeviceID: id, DeviceKind: DeviceKindDaemon, SealingPub: seal, Signer: id},
		},
		{
			name:  "add_no_keys",
			entry: Entry{Version: 1, UserScope: "u", Seq: 1, PrevHash: prev, Kind: KindAdd, DeviceID: id, DeviceKind: DeviceKindBrowser, Signer: id},
		},
		{
			name:  "add_bad_signing_pub_len",
			entry: Entry{Version: 1, UserScope: "u", Seq: 1, PrevHash: prev, Kind: KindAdd, DeviceID: id, DeviceKind: DeviceKindCLI, SigningPub: make([]byte, 16), Signer: id},
		},
		{
			name:  "add_bad_sealing_pub_len",
			entry: Entry{Version: 1, UserScope: "u", Seq: 1, PrevHash: prev, Kind: KindAdd, DeviceID: id, DeviceKind: DeviceKindBrowser, SigningPub: pub, SealingPub: make([]byte, 16), Signer: id},
		},
		{
			name:  "add_with_recovery_pub",
			entry: Entry{Version: 1, UserScope: "u", Seq: 1, PrevHash: prev, Kind: KindAdd, DeviceID: id, DeviceKind: DeviceKindCLI, SigningPub: pub, RecoveryPub: pub, Signer: id},
		},
		{
			name:  "revoke_empty_device_id",
			entry: Entry{Version: 1, UserScope: "u", Seq: 1, PrevHash: prev, Kind: KindRevoke, Signer: id},
		},
		{
			name:  "revoke_with_label",
			entry: Entry{Version: 1, UserScope: "u", Seq: 1, PrevHash: prev, Kind: KindRevoke, DeviceID: id, Label: "x", Signer: id},
		},
		{
			name:  "revoke_with_signing_pub",
			entry: Entry{Version: 1, UserScope: "u", Seq: 1, PrevHash: prev, Kind: KindRevoke, DeviceID: id, SigningPub: pub, Signer: id},
		},
		{
			name:  "set_recovery_without_key",
			entry: Entry{Version: 1, UserScope: "u", Seq: 1, PrevHash: prev, Kind: KindSetRecovery, Signer: id},
		},
		{
			name:  "set_recovery_with_device_id",
			entry: Entry{Version: 1, UserScope: "u", Seq: 1, PrevHash: prev, Kind: KindSetRecovery, DeviceID: id, RecoveryPub: pub, Signer: id},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Encode(tc.entry); !errors.Is(err, ErrInvalidEntry) {
				t.Fatalf("Encode(%s) error = %v, want ErrInvalidEntry", tc.name, err)
			}
		})
	}
}

func TestSignRejectsInvalidPrivateKey(t *testing.T) {
	_, pub := testSigningKey(0x01)
	id, _ := DeviceID(pub)
	e := Entry{
		Version:    EntryVersion,
		UserScope:  "user_1",
		Seq:        0,
		Kind:       KindGenesis,
		DeviceID:   id,
		DeviceKind: DeviceKindDaemon,
		SigningPub: pub,
		CreatedAt:  1,
		Signer:     id,
	}
	if _, err := Sign(e, ed25519.PrivateKey{1, 2, 3}); err == nil {
		t.Fatal("Sign with invalid private key succeeded, want error")
	}
}
