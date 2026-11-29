package contentkey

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
	"testing"
)

var updateVectors = flag.Bool("update", false, "regenerate contentkey interoperability vectors")

type keyRefVector struct {
	Name    string `json:"name"`
	Ref     KeyRef `json:"ref"`
	Encoded string `json:"encoded"`
}

type wrapVector struct {
	Name                string `json:"name"`
	Ref                 KeyRef `json:"ref"`
	RecipientDeviceID   string `json:"recipientDeviceID"`
	RecipientPrivateKey string `json:"recipientPrivateKey"`
	RecipientPublicKey  string `json:"recipientPublicKey"`
	SignerDeviceID      string `json:"signerDeviceID"`
	SignerSeed          string `json:"signerSeed"`
	SignerPublicKey     string `json:"signerPublicKey"`
	ContentKey          string `json:"contentKey"`
	Info                string `json:"info"`
	Statement           string `json:"statement"`
	Enc                 string `json:"enc"`
	Ciphertext          string `json:"ciphertext"`
	Box                 string `json:"box"`
	Signature           string `json:"signature"`
}

type wrapNegativeVector struct {
	Name              string `json:"name"`
	WrapIndex         int    `json:"wrapIndex"`
	AuthorizeAllowed  bool   `json:"authorizeAllowed"`
	RecipientDeviceID string `json:"recipientDeviceID"`
	Ref               KeyRef `json:"ref"`
	Reason            string `json:"reason"`
}

type sealVector struct {
	Name            string `json:"name"`
	Key             string `json:"key"`
	Ref             KeyRef `json:"ref"`
	MessageFullName string `json:"messageFullName"`
	HeaderBytes     string `json:"headerBytes"`
	AAD             string `json:"aad"`
	BodyAAD         string `json:"bodyAad"`
	Salt            string `json:"salt"`
	DerivedKey      string `json:"derivedKey"`
	Nonce           string `json:"nonce"`
	Plaintext       string `json:"plaintext"`
	Ciphertext      string `json:"ciphertext"`
}

type sealNegativeVector struct {
	Name       string `json:"name"`
	SealIndex  int    `json:"sealIndex"`
	Ref        KeyRef `json:"ref"`
	Header     string `json:"header"`
	Salt       string `json:"salt"`
	Ciphertext string `json:"ciphertext"`
	Reason     string `json:"reason"`
}

type keyedHashVector struct {
	Name    string `json:"name"`
	Key     string `json:"key"`
	Purpose string `json:"purpose"`
	Value   string `json:"value"`
	Subkey  string `json:"subkey"`
	Hash    string `json:"hash"`
}

type vectorFile struct {
	Version       int                  `json:"version"`
	Encoding      string               `json:"encoding"`
	KeyRefs       []keyRefVector       `json:"keyRefs"`
	Wraps         []wrapVector         `json:"wraps"`
	WrapNegatives []wrapNegativeVector `json:"wrapNegatives"`
	Seals         []sealVector         `json:"seals"`
	SealNegatives []sealNegativeVector `json:"sealNegatives"`
	KeyedHashes   []keyedHashVector    `json:"keyedHashes"`
}

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestVectors(t *testing.T) {
	const path = "testdata/vectors.json"
	if *updateVectors {
		v := generateVectors(t)
		data, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v vectorFile
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	if v.Version != 1 {
		t.Fatalf("unsupported vector version %d", v.Version)
	}

	verifyKeyRefVectors(t, v.KeyRefs)
	verifyWrapVectors(t, v.Wraps, v.WrapNegatives)
	verifySealVectors(t, v.Seals, v.SealNegatives)
	verifyKeyedHashVectors(t, v.KeyedHashes)
}

func verifyKeyRefVectors(t *testing.T, refs []keyRefVector) {
	t.Helper()
	want := generateKeyRefVectors(t)
	if !reflect.DeepEqual(refs, want) {
		t.Fatal("deterministic keyRef vectors differ")
	}
	for _, kv := range refs {
		got, err := kv.Ref.Encode()
		if err != nil {
			t.Fatalf("keyRef %s: %v", kv.Name, err)
		}
		if !bytes.Equal(got, unhex(t, kv.Encoded)) {
			t.Fatalf("keyRef %s encoded = %x, want %s", kv.Name, got, kv.Encoded)
		}
	}
}

func verifyWrapVectors(t *testing.T, wraps []wrapVector, negatives []wrapNegativeVector) {
	t.Helper()
	if len(wraps) < 2 {
		t.Fatalf("expected at least 2 wrap vectors, got %d", len(wraps))
	}
	for _, wv := range wraps {
		recipientPriv, err := ecdh.X25519().NewPrivateKey(unhex(t, wv.RecipientPrivateKey))
		if err != nil {
			t.Fatalf("wrap %s recipient key: %v", wv.Name, err)
		}
		if !bytes.Equal(recipientPriv.PublicKey().Bytes(), unhex(t, wv.RecipientPublicKey)) {
			t.Fatalf("wrap %s recipient public key differs", wv.Name)
		}
		signerPriv := ed25519.NewKeyFromSeed(unhex(t, wv.SignerSeed))
		signerPub := signerPriv.Public().(ed25519.PublicKey)
		if !bytes.Equal(signerPub, unhex(t, wv.SignerPublicKey)) {
			t.Fatalf("wrap %s signer public key differs", wv.Name)
		}
		box := unhex(t, wv.Box)
		enc := unhex(t, wv.Enc)
		ct := unhex(t, wv.Ciphertext)
		if len(enc) != hpkeEncSize || !bytes.Equal(box, append(enc, ct...)) {
			t.Fatalf("wrap %s HPKE enc/ciphertext split differs", wv.Name)
		}
		refBytes, err := wv.Ref.Encode()
		if err != nil {
			t.Fatalf("wrap %s encode ref: %v", wv.Name, err)
		}
		if !bytes.Equal(wrapInfo(refBytes, wv.RecipientDeviceID), unhex(t, wv.Info)) {
			t.Fatalf("wrap %s info differs", wv.Name)
		}
		if !bytes.Equal(wrapStatement(refBytes, wv.RecipientDeviceID, wv.SignerDeviceID, box), unhex(t, wv.Statement)) {
			t.Fatalf("wrap %s statement differs", wv.Name)
		}
		wrapped := WrappedKey{
			Ref:               wv.Ref,
			RecipientDeviceID: wv.RecipientDeviceID,
			SignerDeviceID:    wv.SignerDeviceID,
			Box:               box,
			Signature:         unhex(t, wv.Signature),
		}
		opened, err := Unwrap(wrapped, wv.RecipientDeviceID, recipientPriv, func(signerID string, ref KeyRef) (ed25519.PublicKey, error) {
			if signerID != wv.SignerDeviceID || ref != wv.Ref {
				return nil, errors.New("unexpected signer or ref")
			}
			return signerPub, nil
		})
		if err != nil || !bytes.Equal(opened, unhex(t, wv.ContentKey)) {
			t.Fatalf("wrap %s Unwrap: %x %v", wv.Name, opened, err)
		}

		fresh, err := Wrap(unhex(t, wv.ContentKey), wv.Ref, wv.RecipientDeviceID, recipientPriv.PublicKey().Bytes(), wv.SignerDeviceID, signerPriv)
		if err != nil {
			t.Fatalf("wrap %s fresh Wrap: %v", wv.Name, err)
		}
		freshOpened, err := Unwrap(fresh, wv.RecipientDeviceID, recipientPriv, func(string, KeyRef) (ed25519.PublicKey, error) {
			return signerPub, nil
		})
		if err != nil || !bytes.Equal(freshOpened, unhex(t, wv.ContentKey)) {
			t.Fatalf("wrap %s fresh Unwrap: %x %v", wv.Name, freshOpened, err)
		}
	}

	if len(negatives) < 3 {
		t.Fatalf("expected at least 3 wrap negative vectors, got %d", len(negatives))
	}
	for _, neg := range negatives {
		base := wraps[neg.WrapIndex]
		recipientPriv, err := ecdh.X25519().NewPrivateKey(unhex(t, base.RecipientPrivateKey))
		if err != nil {
			t.Fatalf("wrap negative %s: %v", neg.Name, err)
		}
		signerPub := unhex(t, base.SignerPublicKey)
		wrapped := WrappedKey{
			Ref:               neg.Ref,
			RecipientDeviceID: base.RecipientDeviceID,
			SignerDeviceID:    base.SignerDeviceID,
			Box:               unhex(t, base.Box),
			Signature:         unhex(t, base.Signature),
		}
		auth := func(string, KeyRef) (ed25519.PublicKey, error) {
			if !neg.AuthorizeAllowed {
				return nil, errors.New("unauthorized signer")
			}
			return signerPub, nil
		}
		if _, err := Unwrap(wrapped, neg.RecipientDeviceID, recipientPriv, auth); err == nil {
			t.Fatalf("wrap negative %s (%s) unexpectedly succeeded", neg.Name, neg.Reason)
		}
	}
}

func verifySealVectors(t *testing.T, seals []sealVector, negatives []sealNegativeVector) {
	t.Helper()
	wantSeals, wantNegatives := generateSealVectors(t)
	if !reflect.DeepEqual(seals, wantSeals) {
		t.Fatal("deterministic seal vectors differ")
	}
	if !reflect.DeepEqual(negatives, wantNegatives) {
		t.Fatal("deterministic seal negative vectors differ")
	}
	for _, sv := range seals {
		key := unhex(t, sv.Key)
		headerBytes := unhex(t, sv.HeaderBytes)
		aad, err := AAD(sv.MessageFullName, headerBytes, sv.Ref)
		if err != nil {
			t.Fatalf("seal %s AAD: %v", sv.Name, err)
		}
		if !bytes.Equal(aad, unhex(t, sv.AAD)) {
			t.Fatalf("seal %s AAD differs", sv.Name)
		}
		refBytes, err := sv.Ref.Encode()
		if err != nil {
			t.Fatalf("seal %s Encode: %v", sv.Name, err)
		}
		if !bytes.Equal(bodyAAD(refBytes, aad), unhex(t, sv.BodyAAD)) {
			t.Fatalf("seal %s bodyAAD differs", sv.Name)
		}
		salt := unhex(t, sv.Salt)
		derived, err := bodyKey(key, salt)
		if err != nil {
			t.Fatalf("seal %s bodyKey: %v", sv.Name, err)
		}
		if !bytes.Equal(derived, unhex(t, sv.DerivedKey)) {
			t.Fatalf("seal %s derivedKey differs", sv.Name)
		}
		plain := unhex(t, sv.Plaintext)
		sealed, err := sealWithSalt(key, sv.Ref, aad, plain, salt)
		if err != nil {
			t.Fatalf("seal %s sealWithSalt: %v", sv.Name, err)
		}
		if !bytes.Equal(sealed.Ciphertext, unhex(t, sv.Ciphertext)) {
			t.Fatalf("seal %s ciphertext differs", sv.Name)
		}
		opened, err := Open(key, sealed, aad)
		if err != nil || !bytes.Equal(opened, plain) {
			t.Fatalf("seal %s Open: %x %v", sv.Name, opened, err)
		}
	}
	for _, neg := range negatives {
		base := seals[neg.SealIndex]
		key := unhex(t, base.Key)
		sealed := Sealed{
			Ref:        neg.Ref,
			Salt:       unhex(t, neg.Salt),
			Ciphertext: unhex(t, neg.Ciphertext),
		}
		if _, err := Open(key, sealed, unhex(t, neg.Header)); err == nil {
			t.Fatalf("seal negative %s (%s) unexpectedly succeeded", neg.Name, neg.Reason)
		}
	}
}

func verifyKeyedHashVectors(t *testing.T, hashes []keyedHashVector) {
	t.Helper()
	want := generateKeyedHashVectors(t)
	if !reflect.DeepEqual(hashes, want) {
		t.Fatal("deterministic keyedHash vectors differ")
	}
	for _, kh := range hashes {
		key := unhex(t, kh.Key)
		subkey, err := keyedHashSubkey(key, kh.Purpose)
		if err != nil {
			t.Fatalf("keyedHash %s subkey: %v", kh.Name, err)
		}
		if !bytes.Equal(subkey, unhex(t, kh.Subkey)) {
			t.Fatalf("keyedHash %s subkey differs", kh.Name)
		}
		got, err := KeyedHash(key, kh.Purpose, kh.Value)
		if err != nil {
			t.Fatalf("keyedHash %s: %v", kh.Name, err)
		}
		if got != kh.Hash {
			t.Fatalf("keyedHash %s = %q, want %q", kh.Name, got, kh.Hash)
		}
	}
}

func generateVectors(t *testing.T) vectorFile {
	t.Helper()
	wraps, wrapNegs := generateWrapVectors(t)
	seals, sealNegs := generateSealVectors(t)
	return vectorFile{
		Version: 1,
		Encoding: "All byte fields are lowercase hex. Lengths are uint32 big-endian. " +
			"KeyRef encodes as scopeKind (1 byte: 1=user, 2=org) || len(scopeID) || scopeID || version (uint32 big-endian). " +
			"HPKE suite is DHKEM(X25519, HKDF-SHA256) / HKDF-SHA256 / AES-256-GCM base mode with empty AAD; box = enc (32 bytes) || ciphertext. " +
			"Wrap info = 'bossanova content key v1\\x00' || field(keyRef) || field(recipientDeviceID). " +
			"Wrap statement = 'bossanova content key wrap v1\\x00' || field(keyRef) || field(recipientDeviceID) || field(signerDeviceID) || field(box). " +
			"AAD = 'bossanova content aad v1\\x00' || field(messageFullName) || field(keyRef) || field(headerBytes). " +
			"Body seal derives a 32-byte key via HKDF-SHA256(key, salt, 'bossanova content body v1\\x00') and encrypts with AES-256-GCM, 12-byte zero nonce, and bodyAAD = 'bossanova content body v1\\x00' || field(keyRef) || field(header). " +
			"In seal vectors, Seal/Open are called with header = aad. " +
			"KeyedHash derives a 32-byte subkey via HKDF-SHA256(key, empty salt, 'bossanova keyed hash v1\\x00' || field(purpose)) and returns lowercase hex HMAC-SHA256(subkey, value).",
		KeyRefs:       generateKeyRefVectors(t),
		Wraps:         wraps,
		WrapNegatives: wrapNegs,
		Seals:         seals,
		SealNegatives: sealNegs,
		KeyedHashes:   generateKeyedHashVectors(t),
	}
}

func generateKeyRefVectors(t *testing.T) []keyRefVector {
	t.Helper()
	cases := []struct {
		name string
		ref  KeyRef
	}{
		{"user-v1", KeyRef{ScopeKind: ScopeUser, ScopeID: "user-vector-1", Version: 1}},
		{"org-v3", KeyRef{ScopeKind: ScopeOrganization, ScopeID: "org-vector-2", Version: 3}},
	}
	out := make([]keyRefVector, 0, len(cases))
	for _, tc := range cases {
		enc, err := tc.ref.Encode()
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, keyRefVector{
			Name:    tc.name,
			Ref:     tc.ref,
			Encoded: hex.EncodeToString(enc),
		})
	}
	return out
}

func generateWrapVectors(t *testing.T) ([]wrapVector, []wrapNegativeVector) {
	t.Helper()
	h := hex.EncodeToString
	specs := []struct {
		name              string
		ref               KeyRef
		recipientDeviceID string
		recipientSeedByte byte
		signerDeviceID    string
		signerSeedByte    byte
		contentKeyByte    byte
	}{
		{
			name:              "user-v1",
			ref:               KeyRef{ScopeKind: ScopeUser, ScopeID: "user-vector-1", Version: 1},
			recipientDeviceID: "device-recipient-1",
			recipientSeedByte: 0x21,
			signerDeviceID:    "device-signer-1",
			signerSeedByte:    0x42,
			contentKeyByte:    0x63,
		},
		{
			name:              "org-v3",
			ref:               KeyRef{ScopeKind: ScopeOrganization, ScopeID: "org-vector-2", Version: 3},
			recipientDeviceID: "device-recipient-2",
			recipientSeedByte: 0x25,
			signerDeviceID:    "device-admin-1",
			signerSeedByte:    0x47,
			contentKeyByte:    0x69,
		},
	}

	wraps := make([]wrapVector, 0, len(specs))
	for _, sp := range specs {
		recipientPriv, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{sp.recipientSeedByte}, 32))
		if err != nil {
			t.Fatal(err)
		}
		signerSeed := bytes.Repeat([]byte{sp.signerSeedByte}, ed25519.SeedSize)
		signerPriv := ed25519.NewKeyFromSeed(signerSeed)
		signerPub := signerPriv.Public().(ed25519.PublicKey)
		contentKey := bytes.Repeat([]byte{sp.contentKeyByte}, KeySize)

		wrapped, err := Wrap(contentKey, sp.ref, sp.recipientDeviceID, recipientPriv.PublicKey().Bytes(), sp.signerDeviceID, signerPriv)
		if err != nil {
			t.Fatal(err)
		}
		refBytes, err := sp.ref.Encode()
		if err != nil {
			t.Fatal(err)
		}
		wraps = append(wraps, wrapVector{
			Name:                sp.name,
			Ref:                 sp.ref,
			RecipientDeviceID:   sp.recipientDeviceID,
			RecipientPrivateKey: h(recipientPriv.Bytes()),
			RecipientPublicKey:  h(recipientPriv.PublicKey().Bytes()),
			SignerDeviceID:      sp.signerDeviceID,
			SignerSeed:          h(signerSeed),
			SignerPublicKey:     h(signerPub),
			ContentKey:          h(contentKey),
			Info:                h(wrapInfo(refBytes, sp.recipientDeviceID)),
			Statement:           h(wrapStatement(refBytes, sp.recipientDeviceID, sp.signerDeviceID, wrapped.Box)),
			Enc:                 h(wrapped.Box[:hpkeEncSize]),
			Ciphertext:          h(wrapped.Box[hpkeEncSize:]),
			Box:                 h(wrapped.Box),
			Signature:           h(wrapped.Signature),
		})
	}

	negatives := []wrapNegativeVector{
		{
			Name:              "unauthorizedSigner",
			WrapIndex:         0,
			AuthorizeAllowed:  false,
			RecipientDeviceID: wraps[0].RecipientDeviceID,
			Ref:               wraps[0].Ref,
			Reason:            "authorize callback rejects signer",
		},
		{
			Name:              "wrongRecipientID",
			WrapIndex:         0,
			AuthorizeAllowed:  true,
			RecipientDeviceID: "device-other-99",
			Ref:               wraps[0].Ref,
			Reason:            "wrap addressed to another recipient device",
		},
		{
			Name:              "wrongRefVersion",
			WrapIndex:         0,
			AuthorizeAllowed:  true,
			RecipientDeviceID: wraps[0].RecipientDeviceID,
			Ref:               KeyRef{ScopeKind: wraps[0].Ref.ScopeKind, ScopeID: wraps[0].Ref.ScopeID, Version: wraps[0].Ref.Version + 1},
			Reason:            "wrong version in key ref",
		},
	}
	return wraps, negatives
}

func generateSealVectors(t *testing.T) ([]sealVector, []sealNegativeVector) {
	t.Helper()
	h := hex.EncodeToString
	zeroNonce := make([]byte, NonceSize)

	specs := []struct {
		name            string
		keyByte         byte
		ref             KeyRef
		messageFullName string
		headerBytes     []byte
		saltByte        byte
		plaintext       []byte
	}{
		{
			name:            "session-body-non-empty",
			keyByte:         0x69,
			ref:             KeyRef{ScopeKind: ScopeOrganization, ScopeID: "org-vector-2", Version: 3},
			messageFullName: "bossanova.v1.Session",
			headerBytes:     []byte("session_id=sess_vec_1;org_id=org-vector-2"),
			saltByte:        0xa1,
			plaintext:       []byte("Fix the content-key seal contract\n"),
		},
		{
			name:            "user-pref-empty-plaintext",
			keyByte:         0x63,
			ref:             KeyRef{ScopeKind: ScopeUser, ScopeID: "user-vector-1", Version: 1},
			messageFullName: "bossanova.v1.UserPreferences",
			headerBytes:     []byte("user_id=user-vector-1"),
			saltByte:        0xb2,
			plaintext:       []byte{},
		},
	}

	seals := make([]sealVector, 0, len(specs))
	for _, sp := range specs {
		key := bytes.Repeat([]byte{sp.keyByte}, KeySize)
		salt := bytes.Repeat([]byte{sp.saltByte}, SaltSize)
		aad, err := AAD(sp.messageFullName, sp.headerBytes, sp.ref)
		if err != nil {
			t.Fatal(err)
		}
		refBytes, err := sp.ref.Encode()
		if err != nil {
			t.Fatal(err)
		}
		derived, err := bodyKey(key, salt)
		if err != nil {
			t.Fatal(err)
		}
		sealed, err := sealWithSalt(key, sp.ref, aad, sp.plaintext, salt)
		if err != nil {
			t.Fatal(err)
		}
		seals = append(seals, sealVector{
			Name:            sp.name,
			Key:             h(key),
			Ref:             sp.ref,
			MessageFullName: sp.messageFullName,
			HeaderBytes:     h(sp.headerBytes),
			AAD:             h(aad),
			BodyAAD:         h(bodyAAD(refBytes, aad)),
			Salt:            h(salt),
			DerivedKey:      h(derived),
			Nonce:           h(zeroNonce),
			Plaintext:       h(sp.plaintext),
			Ciphertext:      h(sealed.Ciphertext),
		})
	}

	baseAAD := unhex(t, seals[0].AAD)
	tamperedAAD := append([]byte(nil), baseAAD...)
	tamperedAAD[len(tamperedAAD)-1] ^= 0x01
	baseCT := unhex(t, seals[0].Ciphertext)
	truncatedCT := baseCT[:len(baseCT)-1]

	negatives := []sealNegativeVector{
		{
			Name:       "tamperedHeader",
			SealIndex:  0,
			Ref:        seals[0].Ref,
			Header:     h(tamperedAAD),
			Salt:       seals[0].Salt,
			Ciphertext: seals[0].Ciphertext,
			Reason:     "tampered header bytes",
		},
		{
			Name:       "wrongRefVersion",
			SealIndex:  0,
			Ref:        KeyRef{ScopeKind: seals[0].Ref.ScopeKind, ScopeID: seals[0].Ref.ScopeID, Version: seals[0].Ref.Version + 1},
			Header:     seals[0].AAD,
			Salt:       seals[0].Salt,
			Ciphertext: seals[0].Ciphertext,
			Reason:     "changed key ref version",
		},
		{
			Name:       "truncatedCiphertext",
			SealIndex:  0,
			Ref:        seals[0].Ref,
			Header:     seals[0].AAD,
			Salt:       seals[0].Salt,
			Ciphertext: h(truncatedCT),
			Reason:     "truncated ciphertext",
		},
	}
	return seals, negatives
}

func generateKeyedHashVectors(t *testing.T) []keyedHashVector {
	t.Helper()
	h := hex.EncodeToString
	specs := []struct {
		name    string
		keyByte byte
		purpose string
		value   string
	}{
		{"issue-lease-v1", 0x69, "issue-lease v1", "BOS-2868"},
		{"agent-account-label-v1", 0x63, "agent-account-label v1", "work-claude"},
		{"same-value-different-purpose", 0x69, "agent-account-label v1", "BOS-2868"},
	}
	out := make([]keyedHashVector, 0, len(specs))
	for _, sp := range specs {
		key := bytes.Repeat([]byte{sp.keyByte}, KeySize)
		subkey, err := keyedHashSubkey(key, sp.purpose)
		if err != nil {
			t.Fatal(err)
		}
		digest, err := KeyedHash(key, sp.purpose, sp.value)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, keyedHashVector{
			Name:    sp.name,
			Key:     h(key),
			Purpose: sp.purpose,
			Value:   sp.value,
			Subkey:  h(subkey),
			Hash:    digest,
		})
	}
	return out
}
