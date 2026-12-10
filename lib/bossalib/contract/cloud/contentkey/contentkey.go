// Package contentkey defines the end-to-end content-key contract: key references,
// signed HPKE key wraps, per-message authenticated body sealing, and purpose-bound
// keyed hashes.
package contentkey

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/hpke"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math"
)

const (
	// KeySize is the byte length of a content key and derived symmetric keys.
	KeySize = 32
	// SaltSize is the byte length of the per-message random salt used by Seal.
	SaltSize = 32
	// NonceSize is the byte length of the AES-256-GCM nonce.
	NonceSize = 12

	hpkeEncSize = 32
	gcmTagSize  = 16

	domainWrapInfo          = "bossanova content key v1\x00"
	domainWrapStatement     = "bossanova content key wrap v1\x00"
	domainAAD               = "bossanova content aad v1\x00"
	domainBody              = "bossanova content body v1\x00"
	domainKeyedHash         = "bossanova keyed hash v1\x00"
	domainDeterministicSalt = "bossanova deterministic salt v1\x00"
)

// ScopeKind identifies whether a content key belongs to a user or an organization.
type ScopeKind uint8

const (
	// ScopeUnspecified is the invalid zero value for ScopeKind.
	ScopeUnspecified ScopeKind = 0
	// ScopeUser identifies a user-scoped content key.
	ScopeUser ScopeKind = 1
	// ScopeOrganization identifies an organization-scoped content key.
	ScopeOrganization ScopeKind = 2
)

// KeyRef names one version of a user or organization content key.
type KeyRef struct {
	ScopeKind ScopeKind `json:"scopeKind"`
	ScopeID   string    `json:"scopeID"`
	Version   uint32    `json:"version"`
}

// Valid reports whether r has a supported scope kind, non-empty scope ID, and version >= 1.
func (r KeyRef) Valid() bool {
	return (r.ScopeKind == ScopeUser || r.ScopeKind == ScopeOrganization) && r.ScopeID != "" && r.Version >= 1
}

// Encode serializes r canonically as:
// scopeKind (1 byte) || uint32_be(len(scopeID)) || scopeID || uint32_be(version).
func (r KeyRef) Encode() ([]byte, error) {
	if !r.Valid() || !fitsUint32(len(r.ScopeID)) {
		return nil, errors.New("contentkey: invalid key ref")
	}
	out := make([]byte, 0, 1+4+len(r.ScopeID)+4)
	out = append(out, byte(r.ScopeKind))
	out = appendField(out, []byte(r.ScopeID))
	return binary.BigEndian.AppendUint32(out, r.Version), nil
}

// WrappedKey carries an HPKE-wrapped content key and the wrapping device's Ed25519 signature.
type WrappedKey struct {
	Ref               KeyRef
	RecipientDeviceID string
	SignerDeviceID    string
	Box               []byte // 32-byte HPKE enc || HPKE ciphertext
	Signature         []byte // 64-byte Ed25519 signature
}

// AuthorizeFunc resolves and authorizes signerDeviceID for ref, returning its Ed25519
// public key or an error if the device is not permitted to wrap keys for that scope.
type AuthorizeFunc func(signerDeviceID string, ref KeyRef) (ed25519.PublicKey, error)

// Sealed carries an encrypted message body alongside its key reference and per-message salt.
type Sealed struct {
	Ref        KeyRef
	Salt       []byte
	Ciphertext []byte
}

func fitsUint32(n int) bool {
	return n >= 0 && uint64(n) <= math.MaxUint32
}

func appendField(data, field []byte) []byte {
	data = binary.BigEndian.AppendUint32(data, uint32(len(field)))
	return append(data, field...)
}

func writeField(w interface{ Write([]byte) (int, error) }, field []byte) {
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(field)))
	_, _ = w.Write(lenBuf[:])
	_, _ = w.Write(field)
}

func wrapInfo(refBytes []byte, recipientDeviceID string) []byte {
	data := make([]byte, 0, len(domainWrapInfo)+8+len(refBytes)+len(recipientDeviceID))
	data = append(data, domainWrapInfo...)
	data = appendField(data, refBytes)
	return appendField(data, []byte(recipientDeviceID))
}

func wrapStatement(refBytes []byte, recipientDeviceID, signerDeviceID string, box []byte) []byte {
	data := make([]byte, 0, len(domainWrapStatement)+16+len(refBytes)+len(recipientDeviceID)+len(signerDeviceID)+len(box))
	data = append(data, domainWrapStatement...)
	data = appendField(data, refBytes)
	data = appendField(data, []byte(recipientDeviceID))
	data = appendField(data, []byte(signerDeviceID))
	return appendField(data, box)
}

func bodyAAD(refBytes, header []byte) []byte {
	data := make([]byte, 0, len(domainBody)+8+len(refBytes)+len(header))
	data = append(data, domainBody...)
	data = appendField(data, refBytes)
	return appendField(data, header)
}

func bodyKey(key, salt []byte) ([]byte, error) {
	return hkdf.Key(sha256.New, key, salt, domainBody, KeySize)
}

func bodyAEAD(key, salt []byte) (cipher.AEAD, error) {
	derived, err := bodyKey(key, salt)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(derived)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func keyedHashSubkey(key []byte, purpose string) ([]byte, error) {
	info := appendField([]byte(domainKeyedHash), []byte(purpose))
	return hkdf.Key(sha256.New, key, nil, string(info), KeySize)
}

// NewKey generates a fresh random 32-byte content key.
func NewKey() ([]byte, error) {
	key := make([]byte, KeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return key, nil
}

// Wrap encrypts key to recipientPub with HPKE base mode (DHKEM-X25519, HKDF-SHA256,
// AES-256-GCM) and signs the wrap statement with signerPriv.
func Wrap(key []byte, ref KeyRef, recipientDeviceID string, recipientPub []byte, signerDeviceID string, signerPriv ed25519.PrivateKey) (WrappedKey, error) {
	refBytes, err := validateWrapInputs(key, ref, recipientDeviceID, signerDeviceID, signerPriv)
	if err != nil {
		return WrappedKey{}, err
	}
	pub, err := ecdh.X25519().NewPublicKey(recipientPub)
	if err != nil {
		return WrappedKey{}, err
	}
	hp, err := hpke.NewDHKEMPublicKey(pub)
	if err != nil {
		return WrappedKey{}, err
	}
	info := wrapInfo(refBytes, recipientDeviceID)
	box, err := hpke.Seal(hp, hpke.HKDFSHA256(), hpke.AES256GCM(), info, key)
	if err != nil {
		return WrappedKey{}, err
	}
	if !fitsUint32(len(box)) {
		return WrappedKey{}, errors.New("contentkey: wrap box too large")
	}
	sig := ed25519.Sign(signerPriv, wrapStatement(refBytes, recipientDeviceID, signerDeviceID, box))
	return WrappedKey{
		Ref:               ref,
		RecipientDeviceID: recipientDeviceID,
		SignerDeviceID:    signerDeviceID,
		Box:               box,
		Signature:         sig,
	}, nil
}

func validateWrapInputs(key []byte, ref KeyRef, recipientDeviceID, signerDeviceID string, signerPriv ed25519.PrivateKey) ([]byte, error) {
	if len(key) != KeySize || recipientDeviceID == "" || signerDeviceID == "" || len(signerPriv) != ed25519.PrivateKeySize {
		return nil, errors.New("contentkey: invalid wrap input")
	}
	if !fitsUint32(len(recipientDeviceID)) || !fitsUint32(len(signerDeviceID)) {
		return nil, errors.New("contentkey: device id too large")
	}
	return ref.Encode()
}

// Unwrap authorizes w's signer and verifies the Ed25519 wrap statement before opening
// the HPKE box for recipientDeviceID.
func Unwrap(w WrappedKey, recipientDeviceID string, recipientPriv *ecdh.PrivateKey, authorize AuthorizeFunc) ([]byte, error) {
	refBytes, err := validateUnwrapInputs(w, recipientDeviceID, recipientPriv, authorize)
	if err != nil {
		return nil, err
	}
	signerPub, err := authorize(w.SignerDeviceID, w.Ref)
	if err != nil {
		return nil, err
	}
	if len(signerPub) != ed25519.PublicKeySize {
		return nil, errors.New("contentkey: invalid signer public key")
	}
	statement := wrapStatement(refBytes, w.RecipientDeviceID, w.SignerDeviceID, w.Box)
	if !ed25519.Verify(signerPub, statement, w.Signature) {
		return nil, errors.New("contentkey: invalid wrap signature")
	}
	hp, err := hpke.NewDHKEMPrivateKey(recipientPriv)
	if err != nil {
		return nil, err
	}
	key, err := hpke.Open(hp, hpke.HKDFSHA256(), hpke.AES256GCM(), wrapInfo(refBytes, recipientDeviceID), w.Box)
	if err != nil {
		return nil, err
	}
	if len(key) != KeySize {
		return nil, errors.New("contentkey: invalid unwrapped key size")
	}
	return key, nil
}

func validateUnwrapInputs(w WrappedKey, recipientDeviceID string, recipientPriv *ecdh.PrivateKey, authorize AuthorizeFunc) ([]byte, error) {
	if recipientDeviceID == "" || w.RecipientDeviceID != recipientDeviceID || w.SignerDeviceID == "" {
		return nil, errors.New("contentkey: recipient or signer mismatch")
	}
	if recipientPriv == nil || recipientPriv.Curve() != ecdh.X25519() || authorize == nil {
		return nil, errors.New("contentkey: invalid unwrap context")
	}
	if len(w.Box) < hpkeEncSize+gcmTagSize || len(w.Signature) != ed25519.SignatureSize {
		return nil, errors.New("contentkey: malformed wrapped key")
	}
	if !fitsUint32(len(w.RecipientDeviceID)) || !fitsUint32(len(w.SignerDeviceID)) || !fitsUint32(len(w.Box)) {
		return nil, errors.New("contentkey: wrap field too large")
	}
	return w.Ref.Encode()
}

// AAD builds the canonical additional authenticated data binding a message's full
// protobuf name, key reference, and identity header bytes.
func AAD(messageFullName string, headerBytes []byte, ref KeyRef) ([]byte, error) {
	if messageFullName == "" || !fitsUint32(len(messageFullName)) || !fitsUint32(len(headerBytes)) {
		return nil, errors.New("contentkey: invalid aad input")
	}
	refBytes, err := ref.Encode()
	if err != nil {
		return nil, err
	}
	data := make([]byte, 0, len(domainAAD)+12+len(messageFullName)+len(refBytes)+len(headerBytes))
	data = append(data, domainAAD...)
	data = appendField(data, []byte(messageFullName))
	data = appendField(data, refBytes)
	return appendField(data, headerBytes), nil
}

// Seal encrypts plaintext under a one-time AES-256-GCM key derived via HKDF-SHA256
// from key and a fresh 32-byte random salt, authenticating ref and header.
//
// AES-256-GCM with a zero 12-byte nonce is safe only because every derived key is
// one-time (fresh 32-byte salt per call).
func Seal(key []byte, ref KeyRef, header, plaintext []byte) (Sealed, error) {
	salt := make([]byte, SaltSize)
	if _, err := rand.Read(salt); err != nil {
		return Sealed{}, err
	}
	return sealWithSalt(key, ref, header, plaintext, salt)
}

// SealDeterministic encrypts plaintext with a 32-byte synthetic salt derived via
// HMAC-SHA256 under an HKDF-SHA256 subkey of key over ref, header, plaintext and
// idempotencyKey. Identical inputs produce byte-identical ciphertexts for
// idempotent retries, while any change to plaintext, header, ref or
// idempotencyKey yields an independent one-time AES-256-GCM key.
func SealDeterministic(key []byte, ref KeyRef, header, plaintext []byte, idempotencyKey string) (Sealed, error) {
	if len(key) != KeySize || !fitsUint32(len(header)) || !fitsUint32(len(plaintext)) || idempotencyKey == "" || !fitsUint32(len(idempotencyKey)) {
		return Sealed{}, errors.New("contentkey: invalid deterministic seal input")
	}
	refBytes, err := ref.Encode()
	if err != nil {
		return Sealed{}, err
	}
	subkey, err := hkdf.Key(sha256.New, key, nil, domainDeterministicSalt, KeySize)
	if err != nil {
		return Sealed{}, err
	}
	defer clear(subkey)
	mac := hmac.New(sha256.New, subkey)
	_, _ = mac.Write([]byte(domainDeterministicSalt))
	writeField(mac, refBytes)
	writeField(mac, header)
	writeField(mac, plaintext)
	writeField(mac, []byte(idempotencyKey))
	return sealWithSalt(key, ref, header, plaintext, mac.Sum(nil))
}

func sealWithSalt(key []byte, ref KeyRef, header, plaintext, salt []byte) (Sealed, error) {
	if len(key) != KeySize || len(salt) != SaltSize || !fitsUint32(len(header)) {
		return Sealed{}, errors.New("contentkey: invalid seal input")
	}
	refBytes, err := ref.Encode()
	if err != nil {
		return Sealed{}, err
	}
	aead, err := bodyAEAD(key, salt)
	if err != nil {
		return Sealed{}, err
	}
	nonce := make([]byte, NonceSize)
	ct := aead.Seal(nil, nonce, plaintext, bodyAAD(refBytes, header))
	saltCopy := append([]byte(nil), salt...)
	return Sealed{
		Ref:        ref,
		Salt:       saltCopy,
		Ciphertext: ct,
	}, nil
}

// Open authenticates sealed.Ref, header, and sealed.Ciphertext under key and returns
// the decrypted plaintext.
func Open(key []byte, sealed Sealed, header []byte) ([]byte, error) {
	if len(key) != KeySize || len(sealed.Salt) != SaltSize || !fitsUint32(len(header)) {
		return nil, errors.New("contentkey: invalid open input")
	}
	refBytes, err := sealed.Ref.Encode()
	if err != nil {
		return nil, err
	}
	aead, err := bodyAEAD(key, sealed.Salt)
	if err != nil {
		return nil, err
	}
	if len(sealed.Ciphertext) < aead.Overhead() {
		return nil, errors.New("contentkey: truncated ciphertext")
	}
	nonce := make([]byte, NonceSize)
	dst := make([]byte, 0, len(sealed.Ciphertext)-aead.Overhead())
	plain, err := aead.Open(dst, nonce, sealed.Ciphertext, bodyAAD(refBytes, header))
	if err != nil {
		return nil, err
	}
	return plain, nil
}

// KeyedHash computes a lowercase hex HMAC-SHA256 digest of value under an HKDF-SHA256
// subkey derived from key and bound to purpose (for example "issue-lease v1" or
// "agent-account-label v1").
func KeyedHash(key []byte, purpose, value string) (string, error) {
	if len(key) != KeySize || purpose == "" || !fitsUint32(len(purpose)) {
		return "", errors.New("contentkey: invalid keyed hash input")
	}
	subkey, err := keyedHashSubkey(key, purpose)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, subkey)
	_, _ = mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil)), nil
}
