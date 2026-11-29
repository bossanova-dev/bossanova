package cloudrpc

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
)

const contentKeyVectorsPath = "../../../../../lib/bossalib/contract/cloud/contentkey/testdata/vectors.json"

type contentKeyRefVector struct {
	Name    string            `json:"name"`
	Ref     contentkey.KeyRef `json:"ref"`
	Encoded string            `json:"encoded"`
}

type contentKeyWrapVector struct {
	Name                string            `json:"name"`
	Ref                 contentkey.KeyRef `json:"ref"`
	RecipientDeviceID   string            `json:"recipientDeviceID"`
	RecipientPrivateKey string            `json:"recipientPrivateKey"`
	SignerDeviceID      string            `json:"signerDeviceID"`
	SignerPublicKey     string            `json:"signerPublicKey"`
	ContentKey          string            `json:"contentKey"`
	Box                 string            `json:"box"`
	Signature           string            `json:"signature"`
}

type contentKeyWrapNegativeVector struct {
	Name              string            `json:"name"`
	WrapIndex         int               `json:"wrapIndex"`
	AuthorizeAllowed  bool              `json:"authorizeAllowed"`
	RecipientDeviceID string            `json:"recipientDeviceID"`
	Ref               contentkey.KeyRef `json:"ref"`
	Reason            string            `json:"reason"`
}

type contentKeySealVector struct {
	Name            string            `json:"name"`
	Key             string            `json:"key"`
	Ref             contentkey.KeyRef `json:"ref"`
	MessageFullName string            `json:"messageFullName"`
	HeaderBytes     string            `json:"headerBytes"`
	AAD             string            `json:"aad"`
	Salt            string            `json:"salt"`
	Plaintext       string            `json:"plaintext"`
	Ciphertext      string            `json:"ciphertext"`
}

type contentKeySealNegativeVector struct {
	Name       string            `json:"name"`
	SealIndex  int               `json:"sealIndex"`
	Ref        contentkey.KeyRef `json:"ref"`
	Header     string            `json:"header"`
	Salt       string            `json:"salt"`
	Ciphertext string            `json:"ciphertext"`
	Reason     string            `json:"reason"`
}

type contentKeyHashVector struct {
	Name    string `json:"name"`
	Key     string `json:"key"`
	Purpose string `json:"purpose"`
	Value   string `json:"value"`
	Hash    string `json:"hash"`
}

type contentKeyVectorFile struct {
	Version       int                            `json:"version"`
	KeyRefs       []contentKeyRefVector          `json:"keyRefs"`
	Wraps         []contentKeyWrapVector         `json:"wraps"`
	WrapNegatives []contentKeyWrapNegativeVector `json:"wrapNegatives"`
	Seals         []contentKeySealVector         `json:"seals"`
	SealNegatives []contentKeySealNegativeVector `json:"sealNegatives"`
	KeyedHashes   []contentKeyHashVector         `json:"keyedHashes"`
}

func decodeContentKeyHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("decode hex %q: %v", s, err)
	}
	return b
}

func TestContentKeyConformance(t *testing.T) {
	data, err := os.ReadFile(contentKeyVectorsPath)
	if err != nil {
		t.Fatalf("read vectors: %v", err)
	}
	var v contentKeyVectorFile
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("unmarshal vectors: %v", err)
	}
	if v.Version != 1 {
		t.Fatalf("unsupported vector version %d", v.Version)
	}

	verifyContentKeyRefs(t, v.KeyRefs)
	verifyContentKeyWraps(t, v.Wraps, v.WrapNegatives)
	verifyContentKeySeals(t, v.Seals, v.SealNegatives)
	verifyContentKeyHashes(t, v.KeyedHashes)
}

func verifyContentKeyRefs(t *testing.T, refs []contentKeyRefVector) {
	t.Helper()
	if len(refs) == 0 {
		t.Fatal("expected non-empty keyRefs vectors")
	}
	for _, kv := range refs {
		got, err := kv.Ref.Encode()
		if err != nil {
			t.Fatalf("keyRef %s encode: %v", kv.Name, err)
		}
		if !bytes.Equal(got, decodeContentKeyHex(t, kv.Encoded)) {
			t.Fatalf("keyRef %s = %x, want %s", kv.Name, got, kv.Encoded)
		}
	}
}

func verifyContentKeyWraps(t *testing.T, wraps []contentKeyWrapVector, negatives []contentKeyWrapNegativeVector) {
	t.Helper()
	if len(wraps) == 0 || len(negatives) == 0 {
		t.Fatalf("expected non-empty wrap vectors (got %d wraps, %d negatives)", len(wraps), len(negatives))
	}
	for _, wv := range wraps {
		recipientPriv, err := ecdh.X25519().NewPrivateKey(decodeContentKeyHex(t, wv.RecipientPrivateKey))
		if err != nil {
			t.Fatalf("wrap %s recipient key: %v", wv.Name, err)
		}
		signerPub := ed25519.PublicKey(decodeContentKeyHex(t, wv.SignerPublicKey))
		wrapped := contentkey.WrappedKey{
			Ref:               wv.Ref,
			RecipientDeviceID: wv.RecipientDeviceID,
			SignerDeviceID:    wv.SignerDeviceID,
			Box:               decodeContentKeyHex(t, wv.Box),
			Signature:         decodeContentKeyHex(t, wv.Signature),
		}
		got, err := contentkey.Unwrap(wrapped, wv.RecipientDeviceID, recipientPriv, func(signerID string, ref contentkey.KeyRef) (ed25519.PublicKey, error) {
			if signerID != wv.SignerDeviceID || ref != wv.Ref {
				return nil, errors.New("unexpected signer or ref")
			}
			return signerPub, nil
		})
		if err != nil || !bytes.Equal(got, decodeContentKeyHex(t, wv.ContentKey)) {
			t.Fatalf("wrap %s Unwrap = (%x, %v), want %s", wv.Name, got, err, wv.ContentKey)
		}
	}
	for _, neg := range negatives {
		base := wraps[neg.WrapIndex]
		recipientPriv, err := ecdh.X25519().NewPrivateKey(decodeContentKeyHex(t, base.RecipientPrivateKey))
		if err != nil {
			t.Fatalf("wrap negative %s recipient key: %v", neg.Name, err)
		}
		signerPub := ed25519.PublicKey(decodeContentKeyHex(t, base.SignerPublicKey))
		wrapped := contentkey.WrappedKey{
			Ref:               neg.Ref,
			RecipientDeviceID: base.RecipientDeviceID,
			SignerDeviceID:    base.SignerDeviceID,
			Box:               decodeContentKeyHex(t, base.Box),
			Signature:         decodeContentKeyHex(t, base.Signature),
		}
		auth := func(string, contentkey.KeyRef) (ed25519.PublicKey, error) {
			if !neg.AuthorizeAllowed {
				return nil, errors.New("unauthorized signer")
			}
			return signerPub, nil
		}
		if _, err := contentkey.Unwrap(wrapped, neg.RecipientDeviceID, recipientPriv, auth); err == nil {
			t.Fatalf("wrap negative %s (%s) unexpectedly succeeded", neg.Name, neg.Reason)
		}
	}
}

func verifyContentKeySeals(t *testing.T, seals []contentKeySealVector, negatives []contentKeySealNegativeVector) {
	t.Helper()
	if len(seals) == 0 || len(negatives) == 0 {
		t.Fatalf("expected non-empty seal vectors (got %d seals, %d negatives)", len(seals), len(negatives))
	}
	for _, sv := range seals {
		aad, err := contentkey.AAD(sv.MessageFullName, decodeContentKeyHex(t, sv.HeaderBytes), sv.Ref)
		if err != nil {
			t.Fatalf("seal %s AAD: %v", sv.Name, err)
		}
		if !bytes.Equal(aad, decodeContentKeyHex(t, sv.AAD)) {
			t.Fatalf("seal %s AAD = %x, want %s", sv.Name, aad, sv.AAD)
		}
		sealed := contentkey.Sealed{
			Ref:        sv.Ref,
			Salt:       decodeContentKeyHex(t, sv.Salt),
			Ciphertext: decodeContentKeyHex(t, sv.Ciphertext),
		}
		plain, err := contentkey.Open(decodeContentKeyHex(t, sv.Key), sealed, aad)
		if err != nil || !bytes.Equal(plain, decodeContentKeyHex(t, sv.Plaintext)) {
			t.Fatalf("seal %s Open = (%x, %v), want %s", sv.Name, plain, err, sv.Plaintext)
		}
	}
	for _, neg := range negatives {
		base := seals[neg.SealIndex]
		sealed := contentkey.Sealed{
			Ref:        neg.Ref,
			Salt:       decodeContentKeyHex(t, neg.Salt),
			Ciphertext: decodeContentKeyHex(t, neg.Ciphertext),
		}
		if _, err := contentkey.Open(decodeContentKeyHex(t, base.Key), sealed, decodeContentKeyHex(t, neg.Header)); err == nil {
			t.Fatalf("seal negative %s (%s) unexpectedly succeeded", neg.Name, neg.Reason)
		}
	}
}

func verifyContentKeyHashes(t *testing.T, hashes []contentKeyHashVector) {
	t.Helper()
	if len(hashes) == 0 {
		t.Fatal("expected non-empty keyedHashes vectors")
	}
	for _, kh := range hashes {
		got, err := contentkey.KeyedHash(decodeContentKeyHex(t, kh.Key), kh.Purpose, kh.Value)
		if err != nil {
			t.Fatalf("keyedHash %s: %v", kh.Name, err)
		}
		if got != kh.Hash {
			t.Fatalf("keyedHash %s = %q, want %q", kh.Name, got, kh.Hash)
		}
	}
}
