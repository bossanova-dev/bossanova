package deviceroster

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"math"
	"strings"
	"testing"
)

type chainBuilder struct {
	t         *testing.T
	userScope string
	records   []Record
	head      *Head
	now       uint64
}

func newChainBuilder(t *testing.T, userScope string) *chainBuilder {
	t.Helper()
	return &chainBuilder{t: t, userScope: userScope, now: 1700000000000}
}

func (b *chainBuilder) appendSigned(e Entry, key ed25519.PrivateKey) Record {
	b.t.Helper()
	e.Version = EntryVersion
	if e.UserScope == "" {
		e.UserScope = b.userScope
	}
	if b.head != nil {
		e.Seq = b.head.Seq + 1
		e.PrevHash = b.head.Hash[:]
	}
	if e.CreatedAt == 0 {
		e.CreatedAt = b.now
		b.now += 1000
	}
	rec, err := Sign(e, key)
	if err != nil {
		b.t.Fatalf("Sign failed: %v", err)
	}
	h := Head{Seq: e.Seq, Hash: EntryHash(rec.Entry)}
	b.records = append(b.records, rec)
	b.head = &h
	return rec
}

func TestVerifyFullLifecycleAndDefensiveCopies(t *testing.T) {
	daemonPriv, daemonPub := testSigningKey(0x01)
	daemonID, _ := DeviceID(daemonPub)
	browserPriv, browserPub := testSigningKey(0x02)
	browserID, _ := DeviceID(browserPub)
	browserSeal := testSealingKey(0x12)
	legacySeal := testSealingKey(0x13)
	legacyID, _ := LegacyDeviceID(legacySeal)
	rec1Priv, rec1Pub := testSigningKey(0x09)
	rec2Priv, rec2Pub := testSigningKey(0x0a)
	_, cliPub := testSigningKey(0x03)
	cliID, _ := DeviceID(cliPub)
	_, macPub := testSigningKey(0x04)
	macID, _ := DeviceID(macPub)

	cb := newChainBuilder(t, "user_alpha")
	cb.appendSigned(Entry{
		Kind:       KindGenesis,
		DeviceID:   daemonID,
		DeviceKind: DeviceKindDaemon,
		Label:      "Work Mac",
		SigningPub: daemonPub,
		CloudID:    "dmn_1",
		Signer:     daemonID,
	}, daemonPriv)
	cb.appendSigned(Entry{
		Kind:       KindAdd,
		DeviceID:   browserID,
		DeviceKind: DeviceKindBrowser,
		Label:      "Chrome",
		SigningPub: browserPub,
		SealingPub: browserSeal,
		CloudID:    "vwr_1",
		Signer:     daemonID,
	}, daemonPriv)
	pinAt1 := *cb.head
	cb.appendSigned(Entry{
		Kind:       KindAdd,
		DeviceID:   legacyID,
		DeviceKind: DeviceKindBrowser,
		Label:      "Old Browser",
		SealingPub: legacySeal,
		CloudID:    "vwr_legacy",
		Signer:     browserID,
	}, browserPriv)
	cb.appendSigned(Entry{
		Kind:        KindSetRecovery,
		RecoveryPub: rec1Pub,
		Signer:      daemonID,
	}, daemonPriv)
	cb.appendSigned(Entry{
		Kind:        KindSetRecovery,
		RecoveryPub: rec2Pub,
		Signer:      browserID,
	}, browserPriv)
	cb.appendSigned(Entry{
		Kind:     KindRevoke,
		DeviceID: browserID,
		Signer:   daemonID,
	}, daemonPriv)
	cb.appendSigned(Entry{
		Kind:       KindAdd,
		DeviceID:   cliID,
		DeviceKind: DeviceKindCLI,
		Label:      "Recovery CLI",
		SigningPub: cliPub,
		CloudID:    "vwr_1",
		Signer:     RecoverySigner,
	}, rec2Priv)
	cb.appendSigned(Entry{
		Kind:       KindAdd,
		DeviceID:   macID,
		DeviceKind: DeviceKindMac,
		Label:      "Mac App",
		SigningPub: macPub,
		Signer:     daemonID,
	}, daemonPriv)

	roster, err := Verify("user_alpha", cb.records, &pinAt1)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if roster.UserScope() != "user_alpha" {
		t.Fatalf("UserScope = %q, want %q", roster.UserScope(), "user_alpha")
	}
	wantGenesisHash := EntryHash(cb.records[0].Entry)
	if roster.GenesisHash() != wantGenesisHash {
		t.Fatalf("GenesisHash = %x, want %x", roster.GenesisHash(), wantGenesisHash)
	}
	if roster.GenesisHash() == roster.Head().Hash {
		t.Fatal("multi-entry GenesisHash unexpectedly equals tip Head.Hash")
	}
	if roster.Head() != *cb.head {
		t.Fatalf("Head = %+v, want %+v", roster.Head(), *cb.head)
	}

	genesisOnly, err := Verify("user_alpha", cb.records[:1], nil)
	if err != nil {
		t.Fatalf("Verify genesis-only failed: %v", err)
	}
	if genesisOnly.UserScope() != "user_alpha" || genesisOnly.GenesisHash() != wantGenesisHash || genesisOnly.GenesisHash() != genesisOnly.Head().Hash {
		t.Fatalf("genesis-only roster mismatch: scope=%q genesis=%x head=%+v", genesisOnly.UserScope(), genesisOnly.GenesisHash(), genesisOnly.Head())
	}
	if !bytes.Equal(roster.RecoveryKey(), rec2Pub) {
		t.Fatalf("RecoveryKey mismatch")
	}

	devs := roster.Devices()
	if len(devs) != 5 {
		t.Fatalf("len(Devices) = %d, want 5", len(devs))
	}
	wantOrder := []string{daemonID, browserID, legacyID, cliID, macID}
	for i, wantID := range wantOrder {
		if devs[i].ID != wantID {
			t.Fatalf("Devices[%d].ID = %q, want %q", i, devs[i].ID, wantID)
		}
	}
	if devs[1].Active || devs[1].RevokedSeq == nil || *devs[1].RevokedSeq != 5 {
		t.Fatalf("revoked browser state wrong: %+v", devs[1])
	}
	if _, ok := roster.Active(browserID); ok {
		t.Fatal("revoked browser reported active")
	}
	if d, ok := roster.ByCloudID("vwr_1"); !ok || d.ID != cliID {
		t.Fatalf("ByCloudID(vwr_1) = (%+v, %v), want %q", d, ok, cliID)
	}
	if _, ok := roster.ByCloudID(""); ok {
		t.Fatal("ByCloudID empty returned ok")
	}

	rk := roster.RecoveryKey()
	rk[0] ^= 0xff
	if !bytes.Equal(roster.RecoveryKey(), rec2Pub) {
		t.Fatal("mutating RecoveryKey() affected Roster")
	}
	devs[0].SigningPub[0] ^= 0xff
	*devs[1].RevokedSeq = 999
	if d, _ := roster.Active(daemonID); !bytes.Equal(d.SigningPub, daemonPub) {
		t.Fatal("mutating Devices() SigningPub affected Roster")
	}
	if d := roster.Devices()[1]; *d.RevokedSeq != 5 {
		t.Fatal("mutating Devices() RevokedSeq affected Roster")
	}

	_, extraPub := testSigningKey(0x05)
	extraID, _ := DeviceID(extraPub)
	badRecAdd := cb.appendSigned(Entry{
		Kind:       KindAdd,
		DeviceID:   extraID,
		DeviceKind: DeviceKindCLI,
		SigningPub: extraPub,
		Signer:     RecoverySigner,
	}, rec1Priv)
	_ = badRecAdd
	if _, err := Verify("user_alpha", cb.records, nil); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("old recovery key after rotation error = %v, want ErrBadSignature", err)
	}
}

func TestVerifyRevokeLastActiveDeviceAllowed(t *testing.T) {
	priv, pub := testSigningKey(0x01)
	id, _ := DeviceID(pub)
	cb := newChainBuilder(t, "user_last")
	cb.appendSigned(Entry{
		Kind:       KindGenesis,
		DeviceID:   id,
		DeviceKind: DeviceKindDaemon,
		SigningPub: pub,
		Signer:     id,
	}, priv)
	cb.appendSigned(Entry{
		Kind:     KindRevoke,
		DeviceID: id,
		Signer:   id,
	}, priv)

	roster, err := Verify("user_last", cb.records, nil)
	if err != nil {
		t.Fatalf("Verify revoking last active device failed: %v", err)
	}
	if _, ok := roster.Active(id); ok {
		t.Fatal("self-revoked device still active")
	}
	devs := roster.Devices()
	if len(devs) != 1 || devs[0].Active || devs[0].RevokedSeq == nil || *devs[0].RevokedSeq != 1 {
		t.Fatalf("unexpected device state: %+v", devs)
	}
}

func TestVerifyHostedServiceAddAndRevoke(t *testing.T) {
	daemonPriv, daemonPub := testSigningKey(0x01)
	daemonID, _ := DeviceID(daemonPub)
	_, gatewayPub := testSigningKey(0x07)
	gatewayID, _ := DeviceID(gatewayPub)
	gatewaySeal := testSealingKey(0x17)

	cb := newChainBuilder(t, "user_hosted")
	cb.appendSigned(Entry{
		Kind:       KindGenesis,
		DeviceID:   daemonID,
		DeviceKind: DeviceKindDaemon,
		Label:      "Work Mac",
		SigningPub: daemonPub,
		CloudID:    "dmn_1",
		Signer:     daemonID,
	}, daemonPriv)
	cb.appendSigned(Entry{
		Kind:       KindAdd,
		DeviceID:   gatewayID,
		DeviceKind: DeviceKindHostedService,
		Label:      "Bossanova hosted MCP gateway",
		SigningPub: gatewayPub,
		SealingPub: gatewaySeal,
		Signer:     daemonID,
	}, daemonPriv)

	roster, err := Verify("user_hosted", cb.records, nil)
	if err != nil {
		t.Fatalf("Verify hosted-service add failed: %v", err)
	}
	got, ok := roster.Active(gatewayID)
	if !ok {
		t.Fatal("hosted-service device not active after add")
	}
	if got.Kind != DeviceKindHostedService || got.Label != "Bossanova hosted MCP gateway" || !bytes.Equal(got.SealingPub, gatewaySeal) {
		t.Fatalf("hosted-service device mismatch: %+v", got)
	}

	cb.appendSigned(Entry{
		Kind:     KindRevoke,
		DeviceID: gatewayID,
		Signer:   daemonID,
	}, daemonPriv)

	revokedRoster, err := Verify("user_hosted", cb.records, nil)
	if err != nil {
		t.Fatalf("Verify hosted-service revoke failed: %v", err)
	}
	if _, ok := revokedRoster.Active(gatewayID); ok {
		t.Fatal("revoked hosted-service device still active")
	}
}

func TestVerifyRejectsAllTamperAndPolicyViolations(t *testing.T) {
	daemonPriv, daemonPub := testSigningKey(0x01)
	daemonID, _ := DeviceID(daemonPub)
	browserPriv, browserPub := testSigningKey(0x02)
	browserID, _ := DeviceID(browserPub)
	browserSeal := testSealingKey(0x12)
	legacySeal := testSealingKey(0x13)
	legacyID, _ := LegacyDeviceID(legacySeal)
	attackerPriv, attackerPub := testSigningKey(0x0f)
	attackerID, _ := DeviceID(attackerPub)
	recPriv, recPub := testSigningKey(0x09)
	_, cliPub := testSigningKey(0x03)
	cliID, _ := DeviceID(cliPub)

	makeBase := func(t *testing.T) *chainBuilder {
		t.Helper()
		cb := newChainBuilder(t, "user_sec")
		cb.appendSigned(Entry{
			Kind:       KindGenesis,
			DeviceID:   daemonID,
			DeviceKind: DeviceKindDaemon,
			Label:      "Daemon",
			SigningPub: daemonPub,
			CloudID:    "dmn_1",
			Signer:     daemonID,
		}, daemonPriv)
		return cb
	}

	t.Run("empty_chain", func(t *testing.T) {
		if _, err := Verify("user_sec", nil, nil); !errors.Is(err, ErrEmptyChain) {
			t.Fatalf("err = %v, want ErrEmptyChain", err)
		}
	})

	t.Run("empty_user_scope", func(t *testing.T) {
		cb := makeBase(t)
		if _, err := Verify("", cb.records, nil); !errors.Is(err, ErrWrongUserScope) {
			t.Fatalf("err = %v, want ErrWrongUserScope", err)
		}
	})

	t.Run("empty_chain_with_pinned_head", func(t *testing.T) {
		cb := makeBase(t)
		if _, err := Verify("user_sec", nil, cb.head); !errors.Is(err, ErrRollback) {
			t.Fatalf("err = %v, want ErrRollback", err)
		}
	})

	t.Run("injected_entry_unknown_signer", func(t *testing.T) {
		cb := makeBase(t)
		cb.appendSigned(Entry{
			Kind:       KindAdd,
			DeviceID:   cliID,
			DeviceKind: DeviceKindCLI,
			SigningPub: cliPub,
			Signer:     attackerID,
		}, attackerPriv)
		if _, err := Verify("user_sec", cb.records, nil); !errors.Is(err, ErrUnauthorizedSigner) {
			t.Fatalf("err = %v, want ErrUnauthorizedSigner", err)
		}
	})

	t.Run("injected_entry_forged_active_signer", func(t *testing.T) {
		cb := makeBase(t)
		cb.appendSigned(Entry{
			Kind:       KindAdd,
			DeviceID:   cliID,
			DeviceKind: DeviceKindCLI,
			SigningPub: cliPub,
			Signer:     daemonID,
		}, attackerPriv)
		if _, err := Verify("user_sec", cb.records, nil); !errors.Is(err, ErrBadSignature) {
			t.Fatalf("err = %v, want ErrBadSignature", err)
		}
	})

	t.Run("altered_byte_in_entry", func(t *testing.T) {
		cb := makeBase(t)
		raw := append([]byte(nil), cb.records[0].Entry...)
		idx := bytes.Index(raw, []byte("Daemon"))
		raw[idx] ^= 0x01
		recs := []Record{{Entry: raw, Signature: cb.records[0].Signature}}
		if _, err := Verify("user_sec", recs, nil); !errors.Is(err, ErrBadSignature) {
			t.Fatalf("err = %v, want ErrBadSignature", err)
		}
	})

	t.Run("bad_signature_length", func(t *testing.T) {
		cb := makeBase(t)
		recs := []Record{{Entry: cb.records[0].Entry, Signature: []byte{1, 2, 3}}}
		if _, err := Verify("user_sec", recs, nil); !errors.Is(err, ErrBadSignature) {
			t.Fatalf("err = %v, want ErrBadSignature", err)
		}
	})

	t.Run("reordered_entries", func(t *testing.T) {
		cb := makeBase(t)
		cb.appendSigned(Entry{
			Kind:       KindAdd,
			DeviceID:   browserID,
			DeviceKind: DeviceKindBrowser,
			SigningPub: browserPub,
			SealingPub: browserSeal,
			Signer:     daemonID,
		}, daemonPriv)
		cb.appendSigned(Entry{
			Kind:       KindAdd,
			DeviceID:   cliID,
			DeviceKind: DeviceKindCLI,
			SigningPub: cliPub,
			Signer:     daemonID,
		}, daemonPriv)
		reordered := []Record{cb.records[0], cb.records[2], cb.records[1]}
		if _, err := Verify("user_sec", reordered, nil); !errors.Is(err, ErrBadSequence) {
			t.Fatalf("err = %v, want ErrBadSequence", err)
		}
	})

	t.Run("bad_prev_hash", func(t *testing.T) {
		cb := makeBase(t)
		badPrev := bytes.Repeat([]byte{0xee}, 32)
		rec, err := Sign(Entry{
			Version:    EntryVersion,
			UserScope:  "user_sec",
			Seq:        1,
			PrevHash:   badPrev,
			Kind:       KindAdd,
			DeviceID:   cliID,
			DeviceKind: DeviceKindCLI,
			SigningPub: cliPub,
			CreatedAt:  1700000001000,
			Signer:     daemonID,
		}, daemonPriv)
		if err != nil {
			t.Fatalf("Sign: %v", err)
		}
		if _, err := Verify("user_sec", []Record{cb.records[0], rec}, nil); !errors.Is(err, ErrBadPrevHash) {
			t.Fatalf("err = %v, want ErrBadPrevHash", err)
		}
	})

	t.Run("signer_revoked_earlier", func(t *testing.T) {
		cb := makeBase(t)
		cb.appendSigned(Entry{
			Kind:       KindAdd,
			DeviceID:   browserID,
			DeviceKind: DeviceKindBrowser,
			SigningPub: browserPub,
			SealingPub: browserSeal,
			Signer:     daemonID,
		}, daemonPriv)
		cb.appendSigned(Entry{
			Kind:     KindRevoke,
			DeviceID: browserID,
			Signer:   daemonID,
		}, daemonPriv)
		cb.appendSigned(Entry{
			Kind:       KindAdd,
			DeviceID:   cliID,
			DeviceKind: DeviceKindCLI,
			SigningPub: cliPub,
			Signer:     browserID,
		}, browserPriv)
		if _, err := Verify("user_sec", cb.records, nil); !errors.Is(err, ErrSignerRevoked) {
			t.Fatalf("err = %v, want ErrSignerRevoked", err)
		}
	})

	t.Run("re_add_revoked_device_id", func(t *testing.T) {
		cb := makeBase(t)
		cb.appendSigned(Entry{
			Kind:       KindAdd,
			DeviceID:   browserID,
			DeviceKind: DeviceKindBrowser,
			SigningPub: browserPub,
			Signer:     daemonID,
		}, daemonPriv)
		cb.appendSigned(Entry{
			Kind:     KindRevoke,
			DeviceID: browserID,
			Signer:   daemonID,
		}, daemonPriv)
		cb.appendSigned(Entry{
			Kind:       KindAdd,
			DeviceID:   browserID,
			DeviceKind: DeviceKindBrowser,
			SigningPub: browserPub,
			Signer:     daemonID,
		}, daemonPriv)
		if _, err := Verify("user_sec", cb.records, nil); !errors.Is(err, ErrDuplicateDevice) {
			t.Fatalf("err = %v, want ErrDuplicateDevice", err)
		}
	})

	t.Run("legacy_browser_cannot_sign", func(t *testing.T) {
		cb := makeBase(t)
		cb.appendSigned(Entry{
			Kind:       KindAdd,
			DeviceID:   legacyID,
			DeviceKind: DeviceKindBrowser,
			SealingPub: legacySeal,
			Signer:     daemonID,
		}, daemonPriv)
		cb.appendSigned(Entry{
			Kind:       KindAdd,
			DeviceID:   cliID,
			DeviceKind: DeviceKindCLI,
			SigningPub: cliPub,
			Signer:     legacyID,
		}, attackerPriv)
		if _, err := Verify("user_sec", cb.records, nil); !errors.Is(err, ErrUnauthorizedSigner) {
			t.Fatalf("err = %v, want ErrUnauthorizedSigner", err)
		}
	})

	t.Run("device_id_mismatch_genesis", func(t *testing.T) {
		cb := newChainBuilder(t, "user_sec")
		cb.appendSigned(Entry{
			Kind:       KindGenesis,
			DeviceID:   cliID,
			DeviceKind: DeviceKindDaemon,
			SigningPub: daemonPub,
			Signer:     cliID,
		}, daemonPriv)
		if _, err := Verify("user_sec", cb.records, nil); !errors.Is(err, ErrDeviceIDMismatch) {
			t.Fatalf("err = %v, want ErrDeviceIDMismatch", err)
		}
	})

	t.Run("genesis_not_self_signed", func(t *testing.T) {
		cb := newChainBuilder(t, "user_sec")
		cb.appendSigned(Entry{
			Kind:       KindGenesis,
			DeviceID:   daemonID,
			DeviceKind: DeviceKindDaemon,
			SigningPub: daemonPub,
			Signer:     browserID,
		}, daemonPriv)
		if _, err := Verify("user_sec", cb.records, nil); !errors.Is(err, ErrInvalidGenesis) {
			t.Fatalf("err = %v, want ErrInvalidGenesis", err)
		}
	})

	t.Run("device_id_mismatch_add_standard", func(t *testing.T) {
		cb := makeBase(t)
		cb.appendSigned(Entry{
			Kind:       KindAdd,
			DeviceID:   browserID,
			DeviceKind: DeviceKindCLI,
			SigningPub: cliPub,
			Signer:     daemonID,
		}, daemonPriv)
		if _, err := Verify("user_sec", cb.records, nil); !errors.Is(err, ErrDeviceIDMismatch) {
			t.Fatalf("err = %v, want ErrDeviceIDMismatch", err)
		}
	})

	t.Run("device_id_mismatch_add_legacy", func(t *testing.T) {
		cb := makeBase(t)
		cb.appendSigned(Entry{
			Kind:       KindAdd,
			DeviceID:   browserID,
			DeviceKind: DeviceKindBrowser,
			SealingPub: legacySeal,
			Signer:     daemonID,
		}, daemonPriv)
		if _, err := Verify("user_sec", cb.records, nil); !errors.Is(err, ErrDeviceIDMismatch) {
			t.Fatalf("err = %v, want ErrDeviceIDMismatch", err)
		}
	})

	t.Run("duplicate_active_cloud_id", func(t *testing.T) {
		cb := makeBase(t)
		cb.appendSigned(Entry{
			Kind:       KindAdd,
			DeviceID:   cliID,
			DeviceKind: DeviceKindCLI,
			SigningPub: cliPub,
			CloudID:    "dmn_1",
			Signer:     daemonID,
		}, daemonPriv)
		if _, err := Verify("user_sec", cb.records, nil); !errors.Is(err, ErrDuplicateCloudID) {
			t.Fatalf("err = %v, want ErrDuplicateCloudID", err)
		}
	})

	t.Run("recovery_add_before_set_recovery", func(t *testing.T) {
		cb := makeBase(t)
		cb.appendSigned(Entry{
			Kind:       KindAdd,
			DeviceID:   cliID,
			DeviceKind: DeviceKindCLI,
			SigningPub: cliPub,
			Signer:     RecoverySigner,
		}, recPriv)
		if _, err := Verify("user_sec", cb.records, nil); !errors.Is(err, ErrNoRecoveryKey) {
			t.Fatalf("err = %v, want ErrNoRecoveryKey", err)
		}
	})

	t.Run("recovery_signed_revoke", func(t *testing.T) {
		cb := makeBase(t)
		cb.appendSigned(Entry{
			Kind:        KindSetRecovery,
			RecoveryPub: recPub,
			Signer:      daemonID,
		}, daemonPriv)
		cb.appendSigned(Entry{
			Kind:     KindRevoke,
			DeviceID: daemonID,
			Signer:   RecoverySigner,
		}, recPriv)
		if _, err := Verify("user_sec", cb.records, nil); !errors.Is(err, ErrRecoveryNotAllowed) {
			t.Fatalf("err = %v, want ErrRecoveryNotAllowed", err)
		}
	})

	t.Run("recovery_signed_set_recovery", func(t *testing.T) {
		cb := makeBase(t)
		cb.appendSigned(Entry{
			Kind:        KindSetRecovery,
			RecoveryPub: recPub,
			Signer:      daemonID,
		}, daemonPriv)
		cb.appendSigned(Entry{
			Kind:        KindSetRecovery,
			RecoveryPub: attackerPub,
			Signer:      RecoverySigner,
		}, recPriv)
		if _, err := Verify("user_sec", cb.records, nil); !errors.Is(err, ErrRecoveryNotAllowed) {
			t.Fatalf("err = %v, want ErrRecoveryNotAllowed", err)
		}
	})

	t.Run("revoke_unknown_device", func(t *testing.T) {
		cb := makeBase(t)
		cb.appendSigned(Entry{
			Kind:     KindRevoke,
			DeviceID: cliID,
			Signer:   daemonID,
		}, daemonPriv)
		if _, err := Verify("user_sec", cb.records, nil); !errors.Is(err, ErrDeviceNotFound) {
			t.Fatalf("err = %v, want ErrDeviceNotFound", err)
		}
	})

	t.Run("revoke_already_revoked", func(t *testing.T) {
		cb := makeBase(t)
		cb.appendSigned(Entry{
			Kind:       KindAdd,
			DeviceID:   browserID,
			DeviceKind: DeviceKindBrowser,
			SigningPub: browserPub,
			Signer:     daemonID,
		}, daemonPriv)
		cb.appendSigned(Entry{
			Kind:     KindRevoke,
			DeviceID: browserID,
			Signer:   daemonID,
		}, daemonPriv)
		cb.appendSigned(Entry{
			Kind:     KindRevoke,
			DeviceID: browserID,
			Signer:   daemonID,
		}, daemonPriv)
		if _, err := Verify("user_sec", cb.records, nil); !errors.Is(err, ErrAlreadyRevoked) {
			t.Fatalf("err = %v, want ErrAlreadyRevoked", err)
		}
	})

	t.Run("wrong_user_scope", func(t *testing.T) {
		cb := makeBase(t)
		if _, err := Verify("user_other", cb.records, nil); !errors.Is(err, ErrWrongUserScope) {
			t.Fatalf("err = %v, want ErrWrongUserScope", err)
		}
	})

	t.Run("rollback_below_pinned_head", func(t *testing.T) {
		cb := makeBase(t)
		cb.appendSigned(Entry{
			Kind:       KindAdd,
			DeviceID:   cliID,
			DeviceKind: DeviceKindCLI,
			SigningPub: cliPub,
			Signer:     daemonID,
		}, daemonPriv)
		pinned := *cb.head
		if _, err := Verify("user_sec", cb.records[:1], &pinned); !errors.Is(err, ErrRollback) {
			t.Fatalf("err = %v, want ErrRollback", err)
		}
	})

	t.Run("fork_at_pinned_head", func(t *testing.T) {
		cbA := makeBase(t)
		cbA.appendSigned(Entry{
			Kind:       KindAdd,
			DeviceID:   cliID,
			DeviceKind: DeviceKindCLI,
			Label:      "Branch A",
			SigningPub: cliPub,
			Signer:     daemonID,
		}, daemonPriv)
		pinnedA := *cbA.head

		cbB := makeBase(t)
		cbB.appendSigned(Entry{
			Kind:       KindAdd,
			DeviceID:   browserID,
			DeviceKind: DeviceKindBrowser,
			Label:      "Branch B",
			SigningPub: browserPub,
			Signer:     daemonID,
		}, daemonPriv)
		if _, err := Verify("user_sec", cbB.records, &pinnedA); !errors.Is(err, ErrRollback) {
			t.Fatalf("err = %v, want ErrRollback", err)
		}
	})
}

func TestCheckNext(t *testing.T) {
	daemonPriv, daemonPub := testSigningKey(0x01)
	daemonID, _ := DeviceID(daemonPub)
	_, cliPub := testSigningKey(0x03)
	cliID, _ := DeviceID(cliPub)

	cb := newChainBuilder(t, "user_chk")
	rec0 := cb.appendSigned(Entry{
		Kind:       KindGenesis,
		DeviceID:   daemonID,
		DeviceKind: DeviceKindDaemon,
		SigningPub: daemonPub,
		Signer:     daemonID,
	}, daemonPriv)
	rec1 := cb.appendSigned(Entry{
		Kind:       KindAdd,
		DeviceID:   cliID,
		DeviceKind: DeviceKindCLI,
		SigningPub: cliPub,
		Signer:     daemonID,
	}, daemonPriv)

	bogusSigRec0 := Record{Entry: rec0.Entry, Signature: make([]byte, ed25519.SignatureSize)}
	head0, entry0, err := CheckNext("user_chk", nil, bogusSigRec0)
	if err != nil {
		t.Fatalf("CheckNext genesis error = %v", err)
	}
	if head0.Seq != 0 || head0.Hash != EntryHash(rec0.Entry) || entry0.Kind != KindGenesis {
		t.Fatalf("unexpected genesis head/entry: %+v %+v", head0, entry0)
	}

	head1, entry1, err := CheckNext("user_chk", &head0, rec1)
	if err != nil {
		t.Fatalf("CheckNext seq 1 error = %v", err)
	}
	if head1.Seq != 1 || head1.Hash != EntryHash(rec1.Entry) || entry1.Kind != KindAdd {
		t.Fatalf("unexpected seq 1 head/entry: %+v %+v", head1, entry1)
	}

	if _, _, err := CheckNext("", nil, rec0); !errors.Is(err, ErrWrongUserScope) {
		t.Fatalf("empty scope err = %v, want ErrWrongUserScope", err)
	}
	if _, _, err := CheckNext("user_other", nil, rec0); !errors.Is(err, ErrWrongUserScope) {
		t.Fatalf("wrong scope err = %v, want ErrWrongUserScope", err)
	}
	if _, _, err := CheckNext("user_chk", nil, Record{Entry: rec0.Entry, Signature: []byte{1}}); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("short sig err = %v, want ErrBadSignature", err)
	}
	if _, _, err := CheckNext("user_chk", nil, rec1); !errors.Is(err, ErrBadSequence) {
		t.Fatalf("non-genesis with nil prev err = %v, want ErrBadSequence", err)
	}
	if _, _, err := CheckNext("user_chk", &head0, rec0); !errors.Is(err, ErrBadSequence) {
		t.Fatalf("genesis with non-nil prev err = %v, want ErrBadSequence", err)
	}
	wrongPrevHead := Head{Seq: 0, Hash: [32]byte{0xff}}
	if _, _, err := CheckNext("user_chk", &wrongPrevHead, rec1); !errors.Is(err, ErrBadPrevHash) {
		t.Fatalf("wrong prevHash err = %v, want ErrBadPrevHash", err)
	}
	maxHead := Head{Seq: math.MaxUint64, Hash: head0.Hash}
	if _, _, err := CheckNext("user_chk", &maxHead, rec1); !errors.Is(err, ErrBadSequence) {
		t.Fatalf("max seq overflow err = %v, want ErrBadSequence", err)
	}
	if _, _, err := CheckNext("user_chk", nil, Record{Entry: []byte("junk"), Signature: make([]byte, 64)}); !errors.Is(err, ErrInvalidEntry) {
		t.Fatalf("corrupt entry err = %v, want ErrInvalidEntry", err)
	}
}

func TestHostedServiceCannotSignOrBeGenesis(t *testing.T) {
	daemonPriv, daemonPub := testSigningKey(0x61)
	daemonID, _ := DeviceID(daemonPub)
	gwPriv, gwPub := testSigningKey(0x62)
	gwID, _ := DeviceID(gwPub)
	gwSeal := testSealingKey(0x63)
	_, extraPub := testSigningKey(0x64)
	extraID, _ := DeviceID(extraPub)
	_, recPub := testSigningKey(0x65)

	if _, err := Encode(Entry{
		Version:    EntryVersion,
		UserScope:  "user_hs",
		Seq:        0,
		Kind:       KindGenesis,
		DeviceID:   gwID,
		DeviceKind: DeviceKindHostedService,
		Label:      "Gateway",
		SigningPub: gwPub,
		SealingPub: gwSeal,
		CreatedAt:  1700000000,
		Signer:     gwID,
	}); !errors.Is(err, ErrInvalidEntry) {
		t.Fatalf("hosted-service genesis Encode err = %v, want ErrInvalidEntry", err)
	}

	makeWithHosted := func(t *testing.T) *chainBuilder {
		t.Helper()
		cb := newChainBuilder(t, "user_hs")
		cb.appendSigned(Entry{
			Kind:       KindGenesis,
			DeviceID:   daemonID,
			DeviceKind: DeviceKindDaemon,
			SigningPub: daemonPub,
			Signer:     daemonID,
		}, daemonPriv)
		cb.appendSigned(Entry{
			Kind:       KindAdd,
			DeviceID:   gwID,
			DeviceKind: DeviceKindHostedService,
			Label:      "Gateway",
			SigningPub: gwPub,
			SealingPub: gwSeal,
			Signer:     daemonID,
		}, daemonPriv)
		return cb
	}

	roster, err := Verify("user_hs", makeWithHosted(t).records, nil)
	if err != nil {
		t.Fatalf("Verify baseline with hosted service: %v", err)
	}
	if dev, ok := roster.Active(gwID); !ok || dev.CanSign() {
		t.Fatalf("hosted service Active=%v CanSign=%v, want active and CanSign=false", ok, dev.CanSign())
	}
	if dev, ok := roster.Active(daemonID); !ok || !dev.CanSign() {
		t.Fatalf("daemon Active=%v CanSign=%v, want active and CanSign=true", ok, dev.CanSign())
	}

	for _, tc := range []struct {
		name  string
		entry Entry
	}{
		{
			name: "hosted_service_signed_add",
			entry: Entry{
				Kind:       KindAdd,
				DeviceID:   extraID,
				DeviceKind: DeviceKindCLI,
				SigningPub: extraPub,
				Signer:     gwID,
			},
		},
		{
			name: "hosted_service_signed_revoke",
			entry: Entry{
				Kind:     KindRevoke,
				DeviceID: daemonID,
				Signer:   gwID,
			},
		},
		{
			name: "hosted_service_signed_set_recovery",
			entry: Entry{
				Kind:        KindSetRecovery,
				RecoveryPub: recPub,
				Signer:      gwID,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cb := makeWithHosted(t)
			cb.appendSigned(tc.entry, gwPriv)
			if _, err := Verify("user_hs", cb.records, nil); !errors.Is(err, ErrUnauthorizedSigner) {
				t.Fatalf("Verify err = %v, want ErrUnauthorizedSigner", err)
			}
		})
	}
}

func TestVerifyUnknownEntryKindFailsClosedWithUpgradeSentinel(t *testing.T) {
	daemonPriv, daemonPub := testSigningKey(0x71)
	daemonID, _ := DeviceID(daemonPub)

	cb := newChainBuilder(t, "user_upgrade")
	cb.appendSigned(Entry{
		Kind:       KindGenesis,
		DeviceID:   daemonID,
		DeviceKind: DeviceKindDaemon,
		Label:      "Work Mac",
		SigningPub: daemonPub,
		CloudID:    "dmn_1",
		Signer:     daemonID,
	}, daemonPriv)

	futureRaw := encodeFields(Entry{
		Version:   EntryVersion,
		UserScope: "user_upgrade",
		Seq:       1,
		PrevHash:  cb.head.Hash[:],
		Kind:      EntryKind("future_capability"),
		DeviceID:  daemonID,
		CreatedAt: 1700000002000,
		Signer:    daemonID,
	})
	futureRec := Record{
		Entry:     futureRaw,
		Signature: ed25519.Sign(daemonPriv, futureRaw),
	}

	records := append(append([]Record(nil), cb.records...), futureRec)
	roster, err := Verify("user_upgrade", records, nil)
	if roster != nil {
		t.Fatalf("Verify returned roster %+v on unknown entry kind, want nil", roster)
	}
	if !errors.Is(err, ErrUnknownEntryKind) {
		t.Fatalf("Verify err = %v, want ErrUnknownEntryKind", err)
	}
	if errors.Is(err, ErrInvalidEntry) {
		t.Fatalf("Verify err = %v, must not match ErrInvalidEntry", err)
	}
	msg := err.Error()
	if !strings.Contains(msg, "older than the device roster") || !strings.Contains(msg, "must be upgraded") {
		t.Fatalf("Verify err %q does not explain that boss must be upgraded", msg)
	}
	if !strings.Contains(msg, `unknown kind "future_capability"`) {
		t.Fatalf("Verify err %q does not include unknown kind as detail", msg)
	}

	if _, _, err := CheckNext("user_upgrade", cb.head, futureRec); !errors.Is(err, ErrUnknownEntryKind) {
		t.Fatalf("CheckNext err = %v, want ErrUnknownEntryKind", err)
	}

	// Forged/unlinked unknown-kind entries must fail structural or signature verification
	// instead of telling the user to upgrade.
	badSigRec := Record{Entry: futureRaw, Signature: make([]byte, ed25519.SignatureSize)}
	if _, err := Verify("user_upgrade", append(append([]Record(nil), cb.records...), badSigRec), nil); !errors.Is(err, ErrBadSignature) || errors.Is(err, ErrUnknownEntryKind) {
		t.Fatalf("Verify(forged signature unknown kind) err = %v, want ErrBadSignature", err)
	}
	shortSigRec := Record{Entry: futureRaw, Signature: []byte{1, 2, 3}}
	if _, err := Verify("user_upgrade", append(append([]Record(nil), cb.records...), shortSigRec), nil); !errors.Is(err, ErrBadSignature) || errors.Is(err, ErrUnknownEntryKind) {
		t.Fatalf("Verify(short signature unknown kind) err = %v, want ErrBadSignature", err)
	}
	if _, _, err := CheckNext("user_upgrade", cb.head, shortSigRec); !errors.Is(err, ErrBadSignature) || errors.Is(err, ErrUnknownEntryKind) {
		t.Fatalf("CheckNext(short signature unknown kind) err = %v, want ErrBadSignature", err)
	}
	wrongPrev := [32]byte{0xde, 0xad}
	unlinkedRaw := encodeFields(Entry{
		Version:   EntryVersion,
		UserScope: "user_upgrade",
		Seq:       1,
		PrevHash:  wrongPrev[:],
		Kind:      EntryKind("future_capability"),
		DeviceID:  daemonID,
		CreatedAt: 1700000002000,
		Signer:    daemonID,
	})
	unlinkedRec := Record{Entry: unlinkedRaw, Signature: ed25519.Sign(daemonPriv, unlinkedRaw)}
	if _, err := Verify("user_upgrade", append(append([]Record(nil), cb.records...), unlinkedRec), nil); !errors.Is(err, ErrBadPrevHash) || errors.Is(err, ErrUnknownEntryKind) {
		t.Fatalf("Verify(unlinked unknown kind) err = %v, want ErrBadPrevHash", err)
	}
	if _, _, err := CheckNext("user_upgrade", cb.head, unlinkedRec); !errors.Is(err, ErrBadPrevHash) || errors.Is(err, ErrUnknownEntryKind) {
		t.Fatalf("CheckNext(unlinked unknown kind) err = %v, want ErrBadPrevHash", err)
	}
	unauthorizedRaw := encodeFields(Entry{
		Version:   EntryVersion,
		UserScope: "user_upgrade",
		Seq:       1,
		PrevHash:  cb.head.Hash[:],
		Kind:      EntryKind("future_capability"),
		DeviceID:  daemonID,
		CreatedAt: 1700000002000,
		Signer:    "dev_unknown",
	})
	unauthorizedRec := Record{Entry: unauthorizedRaw, Signature: ed25519.Sign(daemonPriv, unauthorizedRaw)}
	if _, err := Verify("user_upgrade", append(append([]Record(nil), cb.records...), unauthorizedRec), nil); !errors.Is(err, ErrUnauthorizedSigner) || errors.Is(err, ErrUnknownEntryKind) {
		t.Fatalf("Verify(unauthorized signer unknown kind) err = %v, want ErrUnauthorizedSigner", err)
	}

	emptyKindRaw := encodeFields(Entry{
		Version:   EntryVersion,
		UserScope: "user_upgrade",
		Seq:       1,
		PrevHash:  cb.head.Hash[:],
		Kind:      "",
		DeviceID:  daemonID,
		CreatedAt: 1700000002000,
		Signer:    daemonID,
	})
	emptyKindRec := Record{
		Entry:     emptyKindRaw,
		Signature: ed25519.Sign(daemonPriv, emptyKindRaw),
	}
	if _, err := Verify("user_upgrade", append(append([]Record(nil), cb.records...), emptyKindRec), nil); !errors.Is(err, ErrInvalidEntry) {
		t.Fatalf("Verify(empty kind) err = %v, want ErrInvalidEntry", err)
	}

	state := &verifyState{}
	if err := state.apply("user_upgrade", nil, Entry{Kind: ""}, emptyKindRec, EntryHash(emptyKindRaw)); !errors.Is(err, ErrInvalidEntry) {
		t.Fatalf("verifyState.apply(empty) err = %v, want ErrInvalidEntry", err)
	}
}

func TestVerifyUnknownEntryKindRejectsPendingResetAndPinnedForks(t *testing.T) {
	const scope = "user_f17"
	daemonPriv, daemonPub := testSigningKey(0x81)
	daemonID, _ := DeviceID(daemonPub)
	_, browserPub := testSigningKey(0x82)
	browserID, _ := DeviceID(browserPub)
	_, cliPub := testSigningKey(0x83)
	cliID, _ := DeviceID(cliPub)
	evilPriv, evilPub := testSigningKey(0x84)
	evilID, _ := DeviceID(evilPub)

	makeUnknownRec := func(seq uint64, prev [32]byte, signerID string, key ed25519.PrivateKey) Record {
		raw := encodeFields(Entry{
			Version:   EntryVersion,
			UserScope: scope,
			Seq:       seq,
			PrevHash:  prev[:],
			Kind:      EntryKind("future_capability"),
			DeviceID:  signerID,
			CreatedAt: 1700000010000 + seq,
			Signer:    signerID,
		})
		return Record{Entry: raw, Signature: ed25519.Sign(key, raw)}
	}

	cb := newChainBuilder(t, scope)
	cb.appendSigned(Entry{
		Kind:       KindGenesis,
		DeviceID:   daemonID,
		DeviceKind: DeviceKindDaemon,
		SigningPub: daemonPub,
		Signer:     daemonID,
	}, daemonPriv)
	pin0 := *cb.head
	cb.appendSigned(Entry{
		Kind:       KindAdd,
		DeviceID:   browserID,
		DeviceKind: DeviceKindBrowser,
		SigningPub: browserPub,
		Signer:     daemonID,
	}, daemonPriv)
	pin1 := *cb.head
	cb.appendSigned(Entry{
		Kind:       KindAdd,
		DeviceID:   cliID,
		DeviceKind: DeviceKindCLI,
		SigningPub: cliPub,
		Signer:     daemonID,
	}, daemonPriv)
	pin2 := *cb.head

	t.Run("pending_reset_signer_cannot_trigger_upgrade", func(t *testing.T) {
		resetRec, err := Sign(Entry{
			Version:    EntryVersion,
			UserScope:  scope,
			Seq:        1,
			PrevHash:   pin0.Hash[:],
			Kind:       KindReset,
			DeviceID:   evilID,
			DeviceKind: DeviceKindDaemon,
			SigningPub: evilPub,
			CreatedAt:  1700000005000,
			Signer:     evilID,
		}, evilPriv)
		if err != nil {
			t.Fatalf("Sign reset: %v", err)
		}
		unknownRec := makeUnknownRec(2, EntryHash(resetRec.Entry), evilID, evilPriv)
		chain := []Record{cb.records[0], resetRec, unknownRec}

		_, err = Verify(scope, chain, &pin0)
		if !errors.Is(err, ErrUnauthorizedSigner) || errors.Is(err, ErrUnknownEntryKind) {
			t.Fatalf("Verify(pending reset + unknown kind) err = %v, want ErrUnauthorizedSigner (not ErrUnknownEntryKind)", err)
		}

		// Once the client explicitly pins at the reset head, the new device is active and trusted.
		resetPin := Head{Seq: 1, Hash: EntryHash(resetRec.Entry)}
		if _, err := Verify(scope, chain, &resetPin); !errors.Is(err, ErrUnknownEntryKind) {
			t.Fatalf("Verify(trusted reset + unknown kind) err = %v, want ErrUnknownEntryKind", err)
		}
	})

	t.Run("forked_chain_before_or_at_pinned_head", func(t *testing.T) {
		forgedGenesis, err := Sign(Entry{
			Version:    EntryVersion,
			UserScope:  scope,
			Seq:        0,
			Kind:       KindGenesis,
			DeviceID:   evilID,
			DeviceKind: DeviceKindDaemon,
			SigningPub: evilPub,
			CreatedAt:  1700000000000,
			Signer:     evilID,
		}, evilPriv)
		if err != nil {
			t.Fatalf("Sign forged genesis: %v", err)
		}
		forgedUnknown1 := makeUnknownRec(1, EntryHash(forgedGenesis.Entry), evilID, evilPriv)
		forgedUnknown2 := makeUnknownRec(2, EntryHash(forgedUnknown1.Entry), evilID, evilPriv)

		for _, tc := range []struct {
			name    string
			records []Record
			pinned  Head
		}{
			{name: "pinned_seq_0", records: []Record{forgedGenesis, forgedUnknown1}, pinned: pin0},
			{name: "pinned_seq_1", records: []Record{forgedGenesis, forgedUnknown1}, pinned: pin1},
			{name: "pinned_seq_2", records: []Record{forgedGenesis, forgedUnknown1, forgedUnknown2}, pinned: pin2},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, err := Verify(scope, tc.records, &tc.pinned)
				if !errors.Is(err, ErrRollback) || errors.Is(err, ErrUnknownEntryKind) {
					t.Fatalf("Verify(%s) err = %v, want ErrRollback (not ErrUnknownEntryKind)", tc.name, err)
				}
			})
		}
	})

	t.Run("genuine_unknown_kind_after_pinned_head", func(t *testing.T) {
		unknownRec := makeUnknownRec(2, pin1.Hash, daemonID, daemonPriv)
		chain := []Record{cb.records[0], cb.records[1], unknownRec}
		if _, err := Verify(scope, chain, &pin1); !errors.Is(err, ErrUnknownEntryKind) {
			t.Fatalf("Verify(genuine unknown kind after pin) err = %v, want ErrUnknownEntryKind", err)
		}
	})

	t.Run("saved_pin_at_or_past_unknown_kind_returns_upgrade_error", func(t *testing.T) {
		unknownRec := makeUnknownRec(1, pin0.Hash, daemonID, daemonPriv)
		unknownHash := EntryHash(unknownRec.Entry)
		laterPub, _, err := ed25519.GenerateKey(nil)
		if err != nil {
			t.Fatalf("GenerateKey: %v", err)
		}
		laterID, err := DeviceID(laterPub)
		if err != nil {
			t.Fatalf("DeviceID: %v", err)
		}
		laterAdd, err := Sign(Entry{
			Version:    EntryVersion,
			UserScope:  scope,
			Seq:        2,
			PrevHash:   unknownHash[:],
			Kind:       KindAdd,
			DeviceID:   laterID,
			DeviceKind: DeviceKindCLI,
			SigningPub: laterPub,
			CreatedAt:  1700000015000,
			Signer:     daemonID,
		}, daemonPriv)
		if err != nil {
			t.Fatalf("Sign laterAdd: %v", err)
		}
		chain := []Record{cb.records[0], unknownRec, laterAdd}
		pinAtUnknown := Head{Seq: 1, Hash: unknownHash}
		pinPastUnknown := Head{Seq: 2, Hash: EntryHash(laterAdd.Entry)}

		if _, err := Verify(scope, chain[:2], &pinAtUnknown); !errors.Is(err, ErrUnknownEntryKind) {
			t.Fatalf("Verify(pin at unknown) err = %v, want ErrUnknownEntryKind", err)
		}
		if _, err := Verify(scope, chain, &pinPastUnknown); !errors.Is(err, ErrUnknownEntryKind) {
			t.Fatalf("Verify(pin past unknown) err = %v, want ErrUnknownEntryKind", err)
		}
	})
}

func TestVerifyUntrustedUnknownKindNeverInjectsUpgradeOrEscapeBytes(t *testing.T) {
	const scope = "user_spoof"
	daemonPriv, daemonPub := testSigningKey(0x91)
	daemonID, _ := DeviceID(daemonPub)
	evilPriv, evilPub := testSigningKey(0x92)
	evilID, _ := DeviceID(evilPub)

	cb := newChainBuilder(t, scope)
	cb.appendSigned(Entry{
		Kind:       KindGenesis,
		DeviceID:   daemonID,
		DeviceKind: DeviceKindDaemon,
		Label:      "Daemon",
		SigningPub: daemonPub,
		Signer:     daemonID,
	}, daemonPriv)
	pin0 := *cb.head

	spoofKind := EntryKind(ErrUnknownEntryKind.Error() + "\x1b[31m\rdeviceroster: invalid entry: unknown kind \"x\"")
	// Forged signature at seq 1 must not interpolate untrusted entry.Kind or raw ANSI/CR bytes.
	forgedRaw := encodeFields(Entry{
		Version:   EntryVersion,
		UserScope: scope,
		Seq:       1,
		PrevHash:  pin0.Hash[:],
		Kind:      spoofKind,
		CreatedAt: 1700000002000,
		Signer:    daemonID,
	})
	_, err := Verify(scope, []Record{cb.records[0], {Entry: forgedRaw, Signature: make([]byte, ed25519.SignatureSize)}}, nil)
	if !errors.Is(err, ErrBadSignature) || errors.Is(err, ErrUnknownEntryKind) {
		t.Fatalf("Verify(forged spoof kind) err = %v, want ErrBadSignature", err)
	}
	for _, forbidden := range []string{ErrUnknownEntryKind.Error(), "unknown kind", "\x1b", "\r"} {
		if strings.Contains(err.Error(), forbidden) {
			t.Fatalf("ErrBadSignature %q leaked untrusted content %q", err.Error(), forbidden)
		}
	}

	// Seq-0 unknown kind must not echo spoofed upgrade text.
	seq0Raw := encodeFields(Entry{
		Version:   EntryVersion,
		UserScope: scope,
		Seq:       0,
		Kind:      spoofKind,
		CreatedAt: 1700000001000,
		Signer:    daemonID,
	})
	_, err = Verify(scope, []Record{{Entry: seq0Raw, Signature: make([]byte, ed25519.SignatureSize)}}, nil)
	if !errors.Is(err, ErrInvalidGenesis) {
		t.Fatalf("Verify(seq 0 spoof kind) err = %v, want ErrInvalidGenesis", err)
	}
	if strings.Contains(err.Error(), ErrUnknownEntryKind.Error()) || strings.Contains(err.Error(), "unknown kind") {
		t.Fatalf("ErrInvalidGenesis %q leaked spoofed kind", err.Error())
	}

	// Pending-reset unknown kind must not echo spoofed upgrade text.
	resetRec, err := Sign(Entry{
		Version:    EntryVersion,
		UserScope:  scope,
		Seq:        1,
		PrevHash:   pin0.Hash[:],
		Kind:       KindReset,
		DeviceID:   evilID,
		DeviceKind: DeviceKindCLI,
		SigningPub: evilPub,
		CreatedAt:  1700000003000,
		Signer:     evilID,
	}, evilPriv)
	if err != nil {
		t.Fatalf("Sign reset: %v", err)
	}
	resetHash := EntryHash(resetRec.Entry)
	pendingRaw := encodeFields(Entry{
		Version:   EntryVersion,
		UserScope: scope,
		Seq:       2,
		PrevHash:  resetHash[:],
		Kind:      spoofKind,
		CreatedAt: 1700000004000,
		Signer:    evilID,
	})
	pendingRec := Record{Entry: pendingRaw, Signature: ed25519.Sign(evilPriv, pendingRaw)}
	_, err = Verify(scope, []Record{cb.records[0], resetRec, pendingRec}, &pin0)
	if !errors.Is(err, ErrUnauthorizedSigner) {
		t.Fatalf("Verify(pending reset spoof kind) err = %v, want ErrUnauthorizedSigner", err)
	}
	if strings.Contains(err.Error(), ErrUnknownEntryKind.Error()) || strings.Contains(err.Error(), "unknown kind") {
		t.Fatalf("ErrUnauthorizedSigner %q leaked spoofed kind", err.Error())
	}

	// Invalid UTF-8 in entry.Kind is rejected during decoding.
	badUTF8Raw := encodeFields(Entry{
		Version:   EntryVersion,
		UserScope: scope,
		Seq:       1,
		PrevHash:  pin0.Hash[:],
		Kind:      EntryKind("\xff\xfe"),
		CreatedAt: 1700000005000,
		Signer:    daemonID,
	})
	if _, err := DecodeUnverified(badUTF8Raw); !errors.Is(err, ErrInvalidEntry) {
		t.Fatalf("DecodeUnverified(bad UTF-8 kind) err = %v, want ErrInvalidEntry", err)
	}
}
