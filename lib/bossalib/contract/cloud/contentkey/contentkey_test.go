package contentkey

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"testing"
)

func testWrapFixtures(t *testing.T) (key []byte, ref KeyRef, recipientPriv *ecdh.PrivateKey, signerPriv ed25519.PrivateKey) {
	t.Helper()
	key = bytes.Repeat([]byte{0x11}, KeySize)
	ref = KeyRef{ScopeKind: ScopeUser, ScopeID: "usr_test_1", Version: 1}
	var err error
	recipientPriv, err = ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{0x22}, 32))
	if err != nil {
		t.Fatal(err)
	}
	signerPriv = ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x33}, ed25519.SeedSize))
	return key, ref, recipientPriv, signerPriv
}

func TestKeyRefEncoding(t *testing.T) {
	ref := KeyRef{ScopeKind: ScopeOrganization, ScopeID: "org_42", Version: 7}
	if !ref.Valid() {
		t.Fatal("expected org ref to be valid")
	}
	got, err := ref.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	var want []byte
	want = append(want, byte(ScopeOrganization))
	want = binary.BigEndian.AppendUint32(want, uint32(len("org_42")))
	want = append(want, []byte("org_42")...)
	want = binary.BigEndian.AppendUint32(want, 7)
	if !bytes.Equal(got, want) {
		t.Fatalf("Encode = %x, want %x", got, want)
	}

	invalid := []KeyRef{
		{ScopeKind: ScopeUnspecified, ScopeID: "usr_1", Version: 1},
		{ScopeKind: ScopeKind(99), ScopeID: "usr_1", Version: 1},
		{ScopeKind: ScopeUser, ScopeID: "", Version: 1},
		{ScopeKind: ScopeOrganization, ScopeID: "org_1", Version: 0},
	}
	for _, r := range invalid {
		if r.Valid() {
			t.Fatalf("expected %+v to be invalid", r)
		}
		if _, err := r.Encode(); err == nil {
			t.Fatalf("expected Encode error for invalid ref %+v", r)
		}
	}
}

func TestNewKey(t *testing.T) {
	k1, err := NewKey()
	if err != nil {
		t.Fatalf("NewKey 1: %v", err)
	}
	k2, err := NewKey()
	if err != nil {
		t.Fatalf("NewKey 2: %v", err)
	}
	if len(k1) != KeySize || len(k2) != KeySize {
		t.Fatalf("key lengths = %d, %d; want %d", len(k1), len(k2), KeySize)
	}
	if bytes.Equal(k1, k2) {
		t.Fatal("two generated keys must not be equal")
	}
}

func TestWrapUnwrapRoundTrip(t *testing.T) {
	key, _, recipientPriv, signerPriv := testWrapFixtures(t)
	signerPub := signerPriv.Public().(ed25519.PublicKey)

	refs := []KeyRef{
		{ScopeKind: ScopeUser, ScopeID: "usr_1", Version: 1},
		{ScopeKind: ScopeOrganization, ScopeID: "org_9", Version: 4},
	}
	for _, ref := range refs {
		wrapped, err := Wrap(key, ref, "dev_recipient", recipientPriv.PublicKey().Bytes(), "dev_signer", signerPriv)
		if err != nil {
			t.Fatalf("Wrap %+v: %v", ref, err)
		}
		var gotSigner string
		var gotRef KeyRef
		opened, err := Unwrap(wrapped, "dev_recipient", recipientPriv, func(signerDeviceID string, r KeyRef) (ed25519.PublicKey, error) {
			gotSigner = signerDeviceID
			gotRef = r
			return signerPub, nil
		})
		if err != nil {
			t.Fatalf("Unwrap %+v: %v", ref, err)
		}
		if gotSigner != "dev_signer" || gotRef != ref {
			t.Fatalf("authorize got (%q, %+v), want (%q, %+v)", gotSigner, gotRef, "dev_signer", ref)
		}
		if !bytes.Equal(opened, key) {
			t.Fatalf("opened key mismatch: got %x, want %x", opened, key)
		}
	}

	validRef := KeyRef{ScopeKind: ScopeUser, ScopeID: "usr_1", Version: 1}
	validPub := recipientPriv.PublicKey().Bytes()
	if _, err := Wrap(key[:16], validRef, "dev_r", validPub, "dev_s", signerPriv); err == nil {
		t.Fatal("expected error for short key")
	}
	if _, err := Wrap(key, KeyRef{}, "dev_r", validPub, "dev_s", signerPriv); err == nil {
		t.Fatal("expected error for invalid ref")
	}
	if _, err := Wrap(key, validRef, "", validPub, "dev_s", signerPriv); err == nil {
		t.Fatal("expected error for empty recipient device ID")
	}
	if _, err := Wrap(key, validRef, "dev_r", validPub, "", signerPriv); err == nil {
		t.Fatal("expected error for empty signer device ID")
	}
	if _, err := Wrap(key, validRef, "dev_r", validPub[:16], "dev_s", signerPriv); err == nil {
		t.Fatal("expected error for invalid recipient public key")
	}
	if _, err := Wrap(key, validRef, "dev_r", validPub, "dev_s", signerPriv[:32]); err == nil {
		t.Fatal("expected error for invalid signer private key")
	}
}

func TestUnwrapRejectsUnauthorizedSigner(t *testing.T) {
	key, ref, recipientPriv, signerPriv := testWrapFixtures(t)
	signerPub := signerPriv.Public().(ed25519.PublicKey)
	otherSignerPub := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x44}, ed25519.SeedSize)).Public().(ed25519.PublicKey)

	wrapped, err := Wrap(key, ref, "dev_recipient", recipientPriv.PublicKey().Bytes(), "dev_signer", signerPriv)
	if err != nil {
		t.Fatalf("Wrap: %v", err)
	}

	var allowValid AuthorizeFunc = func(signerDeviceID string, _ KeyRef) (ed25519.PublicKey, error) {
		if signerDeviceID != "dev_signer" {
			return nil, errors.New("unexpected signer")
		}
		return signerPub, nil
	}

	t.Run("authorize returns error", func(t *testing.T) {
		called := false
		_, err := Unwrap(wrapped, "dev_recipient", recipientPriv, func(string, KeyRef) (ed25519.PublicKey, error) {
			called = true
			return nil, errors.New("signer not allowed")
		})
		if !called {
			t.Fatal("expected authorize callback to be called")
		}
		if err == nil {
			t.Fatal("expected error when authorize rejects signer")
		}
	})

	t.Run("authorize returns wrong public key", func(t *testing.T) {
		_, err := Unwrap(wrapped, "dev_recipient", recipientPriv, func(string, KeyRef) (ed25519.PublicKey, error) {
			return otherSignerPub, nil
		})
		if err == nil {
			t.Fatal("expected error when authorize returns different signer key")
		}
	})

	t.Run("authorize returns malformed public key", func(t *testing.T) {
		_, err := Unwrap(wrapped, "dev_recipient", recipientPriv, func(string, KeyRef) (ed25519.PublicKey, error) {
			return ed25519.PublicKey{1, 2, 3}, nil
		})
		if err == nil {
			t.Fatal("expected error when authorize returns short key")
		}
	})

	t.Run("nil authorize callback", func(t *testing.T) {
		if _, err := Unwrap(wrapped, "dev_recipient", recipientPriv, nil); err == nil {
			t.Fatal("expected error for nil authorize callback")
		}
	})

	t.Run("wrap addressed to another recipient device", func(t *testing.T) {
		if _, err := Unwrap(wrapped, "dev_other", recipientPriv, allowValid); err == nil {
			t.Fatal("expected error when recipientDeviceID mismatches wrap")
		}
		mutated := wrapped
		mutated.RecipientDeviceID = "dev_other"
		if _, err := Unwrap(mutated, "dev_other", recipientPriv, allowValid); err == nil {
			t.Fatal("expected error when mutated RecipientDeviceID breaks signature")
		}
	})

	t.Run("tampered signature", func(t *testing.T) {
		mutated := wrapped
		mutated.Signature = append([]byte(nil), wrapped.Signature...)
		mutated.Signature[0] ^= 0x01
		if _, err := Unwrap(mutated, "dev_recipient", recipientPriv, allowValid); err == nil {
			t.Fatal("expected error for tampered signature")
		}
	})

	t.Run("tampered box rejected before HPKE open", func(t *testing.T) {
		mutated := wrapped
		mutated.Box = append([]byte(nil), wrapped.Box...)
		mutated.Box[len(mutated.Box)-1] ^= 0x80
		if _, err := Unwrap(mutated, "dev_recipient", recipientPriv, allowValid); err == nil {
			t.Fatal("expected error for tampered box")
		}
	})

	t.Run("wrong ref version or scope", func(t *testing.T) {
		wrongVersion := wrapped
		wrongVersion.Ref.Version++
		if _, err := Unwrap(wrongVersion, "dev_recipient", recipientPriv, allowValid); err == nil {
			t.Fatal("expected error for wrong ref version")
		}
		wrongScope := wrapped
		wrongScope.Ref.ScopeKind = ScopeOrganization
		if _, err := Unwrap(wrongScope, "dev_recipient", recipientPriv, allowValid); err == nil {
			t.Fatal("expected error for wrong scope kind")
		}
	})

	t.Run("invalid recipient key or short fields", func(t *testing.T) {
		if _, err := Unwrap(wrapped, "dev_recipient", nil, allowValid); err == nil {
			t.Fatal("expected error for nil recipient private key")
		}
		p256Key, err := ecdh.P256().GenerateKey(bytes.NewReader(bytes.Repeat([]byte{0x55}, 64)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Unwrap(wrapped, "dev_recipient", p256Key, allowValid); err == nil {
			t.Fatal("expected error for non-X25519 private key")
		}
		shortBox := wrapped
		shortBox.Box = wrapped.Box[:hpkeEncSize+gcmTagSize-1]
		if _, err := Unwrap(shortBox, "dev_recipient", recipientPriv, allowValid); err == nil {
			t.Fatal("expected error for short box")
		}
		shortSig := wrapped
		shortSig.Signature = wrapped.Signature[:ed25519.SignatureSize-1]
		if _, err := Unwrap(shortSig, "dev_recipient", recipientPriv, allowValid); err == nil {
			t.Fatal("expected error for short signature")
		}
	})
}

func TestSealOpenRoundTripAndDistinctCiphertexts(t *testing.T) {
	key := bytes.Repeat([]byte{0x77}, KeySize)
	ref := KeyRef{ScopeKind: ScopeOrganization, ScopeID: "org_abc", Version: 2}
	aad, err := AAD("bossanova.v1.Session", []byte("id=sess_1"), ref)
	if err != nil {
		t.Fatalf("AAD: %v", err)
	}

	plaintexts := [][]byte{
		[]byte("secret session title and plan"),
		{0x00, 0x01, 0x7f, 0x80, 0xff},
		{},
	}
	for _, pt := range plaintexts {
		sealed, err := Seal(key, ref, aad, pt)
		if err != nil {
			t.Fatalf("Seal(%x): %v", pt, err)
		}
		if sealed.Ref != ref || len(sealed.Salt) != SaltSize {
			t.Fatalf("unexpected sealed envelope: ref=%+v saltLen=%d", sealed.Ref, len(sealed.Salt))
		}
		got, err := Open(key, sealed, aad)
		if err != nil {
			t.Fatalf("Open(%x): %v", pt, err)
		}
		if !bytes.Equal(got, pt) {
			t.Fatalf("Open(%x) = %x", pt, got)
		}
	}

	seenSalts := make(map[string]struct{}, 20)
	seenCTs := make(map[string]struct{}, 20)
	sample := []byte("identical plaintext")
	for range 20 {
		sealed, err := Seal(key, ref, aad, sample)
		if err != nil {
			t.Fatalf("Seal: %v", err)
		}
		saltHex := hex.EncodeToString(sealed.Salt)
		ctHex := hex.EncodeToString(sealed.Ciphertext)
		if _, dup := seenSalts[saltHex]; dup {
			t.Fatalf("duplicate salt across Seal calls: %s", saltHex)
		}
		if _, dup := seenCTs[ctHex]; dup {
			t.Fatalf("duplicate ciphertext across Seal calls: %s", ctHex)
		}
		seenSalts[saltHex] = struct{}{}
		seenCTs[ctHex] = struct{}{}
	}

	if _, err := AAD("", []byte("h"), ref); err == nil {
		t.Fatal("expected AAD error for empty messageFullName")
	}
	if _, err := AAD("bossanova.v1.Session", []byte("h"), KeyRef{}); err == nil {
		t.Fatal("expected AAD error for invalid KeyRef")
	}
	aadOtherMsg, err := AAD("bossanova.v1.Command", []byte("id=sess_1"), ref)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(aad, aadOtherMsg) {
		t.Fatal("AAD must differ across messageFullName")
	}
}

func TestSealDeterministic(t *testing.T) {
	key := bytes.Repeat([]byte{0x77}, KeySize)
	ref := KeyRef{ScopeKind: ScopeOrganization, ScopeID: "org_abc", Version: 2}
	header := []byte("header-aad")
	plaintext := []byte("idempotent note body")

	first, err := SealDeterministic(key, ref, header, plaintext, "idem-1")
	if err != nil {
		t.Fatalf("SealDeterministic first: %v", err)
	}
	second, err := SealDeterministic(key, ref, header, plaintext, "idem-1")
	if err != nil {
		t.Fatalf("SealDeterministic second: %v", err)
	}
	if !bytes.Equal(first.Salt, second.Salt) || !bytes.Equal(first.Ciphertext, second.Ciphertext) {
		t.Fatalf("identical inputs produced different sealed outputs")
	}
	opened, err := Open(key, first, header)
	if err != nil || !bytes.Equal(opened, plaintext) {
		t.Fatalf("Open(first) = (%q, %v), want %q", opened, err, plaintext)
	}

	diffBody, err := SealDeterministic(key, ref, header, []byte("different body"), "idem-1")
	if err != nil {
		t.Fatalf("SealDeterministic diffBody: %v", err)
	}
	if bytes.Equal(first.Salt, diffBody.Salt) || bytes.Equal(first.Ciphertext, diffBody.Ciphertext) {
		t.Fatal("different plaintext must produce an independent salt and ciphertext")
	}

	diffKey, err := SealDeterministic(key, ref, header, plaintext, "idem-2")
	if err != nil {
		t.Fatalf("SealDeterministic diffKey: %v", err)
	}
	if bytes.Equal(first.Salt, diffKey.Salt) || bytes.Equal(first.Ciphertext, diffKey.Ciphertext) {
		t.Fatal("different idempotency key must produce an independent salt and ciphertext")
	}

	diffHeader, err := SealDeterministic(key, ref, []byte("other-aad"), plaintext, "idem-1")
	if err != nil {
		t.Fatalf("SealDeterministic diffHeader: %v", err)
	}
	if bytes.Equal(first.Salt, diffHeader.Salt) {
		t.Fatal("different header must produce an independent salt")
	}

	if _, err := SealDeterministic(key, ref, header, plaintext, ""); err == nil {
		t.Fatal("expected error for empty idempotency key")
	}
}

func TestOpenRejectsTamperedHeader(t *testing.T) {
	key := bytes.Repeat([]byte{0x88}, KeySize)
	ref := KeyRef{ScopeKind: ScopeOrganization, ScopeID: "org_seal", Version: 3}
	header := []byte("raw-identity-header")
	plaintext := []byte("confidential body payload")

	sealed, err := Seal(key, ref, header, plaintext)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}

	t.Run("tampered header", func(t *testing.T) {
		badHeader := append([]byte(nil), header...)
		badHeader[0] ^= 0x01
		if _, err := Open(key, sealed, badHeader); err == nil {
			t.Fatal("expected error for tampered header")
		}
		if _, err := Open(key, sealed, nil); err == nil {
			t.Fatal("expected error for empty header")
		}
	})

	t.Run("changed key ref", func(t *testing.T) {
		wrongVersion := sealed
		wrongVersion.Ref.Version++
		if _, err := Open(key, wrongVersion, header); err == nil {
			t.Fatal("expected error for changed ref version")
		}
		wrongScope := sealed
		wrongScope.Ref.ScopeKind = ScopeUser
		if _, err := Open(key, wrongScope, header); err == nil {
			t.Fatal("expected error for changed ref scope kind")
		}
		wrongScopeID := sealed
		wrongScopeID.Ref.ScopeID = "org_other"
		if _, err := Open(key, wrongScopeID, header); err == nil {
			t.Fatal("expected error for changed ref scope ID")
		}
		invalidRef := sealed
		invalidRef.Ref = KeyRef{}
		if _, err := Open(key, invalidRef, header); err == nil {
			t.Fatal("expected error for invalid ref")
		}
	})

	t.Run("truncated ciphertext", func(t *testing.T) {
		cases := [][]byte{
			nil,
			{},
			make([]byte, gcmTagSize-1),
			sealed.Ciphertext[:len(sealed.Ciphertext)-1],
		}
		for _, ct := range cases {
			truncated := sealed
			truncated.Ciphertext = ct
			if _, err := Open(key, truncated, header); err == nil {
				t.Fatalf("expected error for truncated ciphertext len=%d", len(ct))
			}
		}
	})

	t.Run("tampered ciphertext salt or key", func(t *testing.T) {
		badCT := sealed
		badCT.Ciphertext = append([]byte(nil), sealed.Ciphertext...)
		badCT.Ciphertext[0] ^= 0x01
		if _, err := Open(key, badCT, header); err == nil {
			t.Fatal("expected error for mutated ciphertext")
		}

		badSalt := sealed
		badSalt.Salt = append([]byte(nil), sealed.Salt...)
		badSalt.Salt[0] ^= 0x01
		if _, err := Open(key, badSalt, header); err == nil {
			t.Fatal("expected error for mutated salt")
		}

		shortSalt := sealed
		shortSalt.Salt = sealed.Salt[:SaltSize-1]
		if _, err := Open(key, shortSalt, header); err == nil {
			t.Fatal("expected error for short salt")
		}

		wrongKey := append([]byte(nil), key...)
		wrongKey[0] ^= 0x01
		if _, err := Open(wrongKey, sealed, header); err == nil {
			t.Fatal("expected error for wrong key")
		}
		if _, err := Open(key[:16], sealed, header); err == nil {
			t.Fatal("expected error for short key")
		}
	})
}

func TestKeyedHash(t *testing.T) {
	key1 := bytes.Repeat([]byte{0x91}, KeySize)
	key2 := bytes.Repeat([]byte{0x92}, KeySize)

	h1, err := KeyedHash(key1, "issue-lease v1", "BOS-2868")
	if err != nil {
		t.Fatalf("KeyedHash: %v", err)
	}
	h1Again, err := KeyedHash(key1, "issue-lease v1", "BOS-2868")
	if err != nil {
		t.Fatalf("KeyedHash repeat: %v", err)
	}
	if h1 != h1Again {
		t.Fatalf("KeyedHash not deterministic: %q vs %q", h1, h1Again)
	}
	if len(h1) != 64 {
		t.Fatalf("KeyedHash hex length = %d, want 64", len(h1))
	}
	if _, err := hex.DecodeString(h1); err != nil {
		t.Fatalf("KeyedHash not valid hex: %v", err)
	}

	hDiffPurpose, err := KeyedHash(key1, "agent-account-label v1", "BOS-2868")
	if err != nil {
		t.Fatalf("KeyedHash diff purpose: %v", err)
	}
	if h1 == hDiffPurpose {
		t.Fatal("KeyedHash must differ across purposes")
	}

	hDiffValue, err := KeyedHash(key1, "issue-lease v1", "BOS-2869")
	if err != nil {
		t.Fatalf("KeyedHash diff value: %v", err)
	}
	if h1 == hDiffValue {
		t.Fatal("KeyedHash must differ across values")
	}

	hDiffKey, err := KeyedHash(key2, "issue-lease v1", "BOS-2868")
	if err != nil {
		t.Fatalf("KeyedHash diff key: %v", err)
	}
	if h1 == hDiffKey {
		t.Fatal("KeyedHash must differ across keys")
	}

	hEmptyValue, err := KeyedHash(key1, "agent-account-label v1", "")
	if err != nil || len(hEmptyValue) != 64 {
		t.Fatalf("KeyedHash empty value: %q %v", hEmptyValue, err)
	}

	if _, err := KeyedHash(key1[:16], "issue-lease v1", "BOS-2868"); err == nil {
		t.Fatal("expected error for short key")
	}
	if _, err := KeyedHash(key1, "", "BOS-2868"); err == nil {
		t.Fatal("expected error for empty purpose")
	}
}
