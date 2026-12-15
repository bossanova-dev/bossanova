package deviceroster

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"unicode/utf8"
)

const (
	// EntryVersion is the current canonical roster entry format version.
	EntryVersion uint8 = 1

	// RecoverySigner is the literal signer value for recovery-signed add entries.
	RecoverySigner = "recovery"

	entryFieldCount = 14
)

// EntryKind identifies the operation a roster entry performs.
type EntryKind string

const (
	KindGenesis     EntryKind = "genesis"
	KindAdd         EntryKind = "add"
	KindRevoke      EntryKind = "revoke"
	KindSetRecovery EntryKind = "set_recovery"
	// KindSetSealing publishes the sealing key of an active device whose entry has none.
	// The device signs it with its own roster signing key; see applySetSealing.
	KindSetSealing EntryKind = "set_sealing"
	// KindReset starts a new roster epoch after every device and the recovery
	// phrase are lost. The new device signs it itself; applying it revokes every
	// earlier device, clears the recovery key and adds the new device. A client
	// pinned below a reset treats it as pending until a person re-trusts it.
	KindReset EntryKind = "reset"
)

// DeviceKind identifies the platform or role of a device on the roster.
type DeviceKind string

const (
	DeviceKindDaemon        DeviceKind = "daemon"
	DeviceKindBrowser       DeviceKind = "browser"
	DeviceKindCLI           DeviceKind = "cli"
	DeviceKindMac           DeviceKind = "mac"
	DeviceKindHostedService DeviceKind = "hosted-service"
)

// Entry is the decoded form of a single roster log entry.
type Entry struct {
	Version     uint8
	UserScope   string
	Seq         uint64
	PrevHash    []byte
	Kind        EntryKind
	DeviceID    string
	DeviceKind  DeviceKind
	Label       string
	SigningPub  ed25519.PublicKey
	SealingPub  []byte
	CloudID     string
	RecoveryPub ed25519.PublicKey
	CreatedAt   uint64
	Signer      string
}

// Record pairs a canonical encoded entry with its detached Ed25519 signature.
type Record struct {
	Entry     []byte
	Signature []byte
}

// Head identifies a specific position and entry hash in the roster chain.
type Head struct {
	Seq  uint64
	Hash [32]byte
}

// Encode serializes entry into its canonical framed byte representation.
// A zero Version defaults to EntryVersion; any other non-current version is rejected.
func Encode(entry Entry) ([]byte, error) {
	if entry.Version == 0 {
		entry.Version = EntryVersion
	}
	if err := validateEntry(entry); err != nil {
		return nil, err
	}
	return encodeFields(entry), nil
}

// encodeFields frames entry without validation; Encode is the only production caller.
func encodeFields(entry Entry) []byte {
	var seqBuf [8]byte
	binary.BigEndian.PutUint64(seqBuf[:], entry.Seq)
	var createdAtBuf [8]byte
	binary.BigEndian.PutUint64(createdAtBuf[:], entry.CreatedAt)

	return frame(
		DomainEntry,
		[]byte{entry.Version},
		[]byte(entry.UserScope),
		seqBuf[:],
		entry.PrevHash,
		[]byte(entry.Kind),
		[]byte(entry.DeviceID),
		[]byte(entry.DeviceKind),
		[]byte(entry.Label),
		entry.SigningPub,
		entry.SealingPub,
		[]byte(entry.CloudID),
		entry.RecoveryPub,
		createdAtBuf[:],
		[]byte(entry.Signer),
	)
}

// Decode strictly parses canonical roster entry bytes into an Entry.
func Decode(raw []byte) (Entry, error) {
	entry, err := decodeRaw(raw)
	if err != nil {
		return Entry{}, err
	}
	if !isKnownKind(entry.Kind) {
		return Entry{}, fmt.Errorf("%w: unknown kind %q", ErrUnknownEntryKind, entry.Kind)
	}
	return entry, nil
}

// DecodeUnverified parses canonical roster entry bytes and validates framing
// and common fields (plus operation-specific fields for known kinds), without
// rejecting unknown non-empty entry kinds.
//
// Use DecodeUnverified only for pre-verification metadata checks (such as
// sequence and hash checks) before passing records to Verify. Callers must not
// trust its result or treat an unknown kind as an upgrade error until Verify
// has checked chain linkage, pinned head, and signer authorization.
func DecodeUnverified(raw []byte) (Entry, error) {
	return decodeRaw(raw)
}

// decodeRaw parses canonical entry bytes and validates common fields (and
// operation-specific fields for known kinds), leaving unknown non-empty kinds
// for callers that verify chain linkage and signatures first.
func decodeRaw(raw []byte) (Entry, error) {
	fields, err := unframe(raw, DomainEntry, entryFieldCount)
	if err != nil {
		return Entry{}, err
	}
	if len(fields[0]) != 1 {
		return Entry{}, fmt.Errorf("%w: version field length %d, want 1", ErrInvalidEntry, len(fields[0]))
	}
	if len(fields[2]) != 8 {
		return Entry{}, fmt.Errorf("%w: seq field length %d, want 8", ErrInvalidEntry, len(fields[2]))
	}
	if len(fields[12]) != 8 {
		return Entry{}, fmt.Errorf("%w: created_at field length %d, want 8", ErrInvalidEntry, len(fields[12]))
	}
	entry := Entry{
		Version:     fields[0][0],
		UserScope:   string(fields[1]),
		Seq:         binary.BigEndian.Uint64(fields[2]),
		PrevHash:    cloneBytes(fields[3]),
		Kind:        EntryKind(fields[4]),
		DeviceID:    string(fields[5]),
		DeviceKind:  DeviceKind(fields[6]),
		Label:       string(fields[7]),
		SigningPub:  ed25519.PublicKey(cloneBytes(fields[8])),
		SealingPub:  cloneBytes(fields[9]),
		CloudID:     string(fields[10]),
		RecoveryPub: ed25519.PublicKey(cloneBytes(fields[11])),
		CreatedAt:   binary.BigEndian.Uint64(fields[12]),
		Signer:      string(fields[13]),
	}
	if err := validateCommonFields(entry); err != nil {
		return Entry{}, err
	}
	if entry.Kind == "" {
		return Entry{}, fmt.Errorf("%w: empty kind", ErrInvalidEntry)
	}
	if isKnownKind(entry.Kind) {
		if err := validateOperationFields(entry); err != nil {
			return Entry{}, err
		}
	}
	return entry, nil
}

// Sign encodes entry canonically and signs the resulting bytes with key.
func Sign(entry Entry, key ed25519.PrivateKey) (Record, error) {
	if len(key) != ed25519.PrivateKeySize {
		return Record{}, fmt.Errorf("deviceroster: signing private key length %d, want %d", len(key), ed25519.PrivateKeySize)
	}
	raw, err := Encode(entry)
	if err != nil {
		return Record{}, err
	}
	return Record{
		Entry:     raw,
		Signature: ed25519.Sign(key, raw),
	}, nil
}

// EntryHash returns the SHA-256 digest of an entry's canonical encoded bytes.
func EntryHash(canonical []byte) [32]byte {
	return sha256.Sum256(canonical)
}

func frame(domain string, fields ...[]byte) []byte {
	size := len(domain)
	for _, f := range fields {
		size += 4 + len(f)
	}
	buf := make([]byte, 0, size)
	buf = append(buf, domain...)
	for _, f := range fields {
		buf = binary.BigEndian.AppendUint32(buf, uint32(len(f)))
		buf = append(buf, f...)
	}
	return buf
}

func unframe(raw []byte, domain string, fieldCount int) ([][]byte, error) {
	if !bytes.HasPrefix(raw, []byte(domain)) {
		return nil, fmt.Errorf("%w: wrong domain prefix", ErrInvalidEntry)
	}
	rest := raw[len(domain):]
	fields := make([][]byte, fieldCount)
	for i := range fieldCount {
		if len(rest) < 4 {
			return nil, fmt.Errorf("%w: truncated length for field %d", ErrInvalidEntry, i)
		}
		n := binary.BigEndian.Uint32(rest[:4])
		rest = rest[4:]
		if uint64(n) > uint64(len(rest)) {
			return nil, fmt.Errorf("%w: truncated payload for field %d", ErrInvalidEntry, i)
		}
		fields[i] = rest[:n]
		rest = rest[n:]
	}
	if len(rest) != 0 {
		return nil, fmt.Errorf("%w: %d trailing bytes", ErrInvalidEntry, len(rest))
	}
	return fields, nil
}

func isValidDeviceKind(kind DeviceKind) bool {
	switch kind {
	case DeviceKindDaemon, DeviceKindBrowser, DeviceKindCLI, DeviceKindMac, DeviceKindHostedService:
		return true
	default:
		return false
	}
}

// CanSign reports whether devices of this kind are permitted to hold signing
// authority for user/organization roster mutations, content-key wraps, and
// bosso device authentication. Hosted services never hold this authority; see
// CanSignCommands for daemon-command signing.
func (k DeviceKind) CanSign() bool {
	return isValidDeviceKind(k) && k != DeviceKindHostedService
}

// CanSignCommands reports whether devices of this kind are permitted to sign
// daemon commands verified against the owner's roster. Every valid device kind,
// including hosted services, may sign daemon commands.
func (k DeviceKind) CanSignCommands() bool {
	return isValidDeviceKind(k)
}

func isKnownKind(kind EntryKind) bool {
	switch kind {
	case KindGenesis, KindAdd, KindRevoke, KindSetRecovery, KindSetSealing, KindReset:
		return true
	default:
		return false
	}
}

func validateEntry(e Entry) error {
	if err := validateCommonFields(e); err != nil {
		return err
	}
	return validateOperationFields(e)
}

func validateOperationFields(e Entry) error {
	switch e.Kind {
	case KindGenesis:
		return validateGenesisFields(e)
	case KindAdd:
		return validateAddFields(e)
	case KindRevoke:
		return validateRevokeFields(e)
	case KindSetRecovery:
		return validateSetRecoveryFields(e)
	case KindSetSealing:
		return validateSetSealingFields(e)
	case KindReset:
		return validateResetFields(e)
	case "":
		return fmt.Errorf("%w: empty kind", ErrInvalidEntry)
	default:
		return fmt.Errorf("%w: unknown kind %q", ErrUnknownEntryKind, e.Kind)
	}
}

func validateCommonFields(e Entry) error {
	if e.Version != EntryVersion {
		return fmt.Errorf("%w: unsupported version %d", ErrInvalidEntry, e.Version)
	}
	if e.UserScope == "" || !utf8.ValidString(e.UserScope) {
		return fmt.Errorf("%w: invalid user_scope", ErrInvalidEntry)
	}
	if e.Signer == "" || !utf8.ValidString(e.Signer) {
		return fmt.Errorf("%w: invalid signer", ErrInvalidEntry)
	}
	if !utf8.ValidString(string(e.Kind)) {
		return fmt.Errorf("%w: invalid kind", ErrInvalidEntry)
	}
	if !utf8.ValidString(e.DeviceID) || !utf8.ValidString(e.Label) || !utf8.ValidString(e.CloudID) {
		return fmt.Errorf("%w: invalid UTF-8 string field", ErrInvalidEntry)
	}
	if e.Seq == 0 && len(e.PrevHash) != 0 {
		return fmt.Errorf("%w: genesis prev_hash must be empty", ErrInvalidEntry)
	}
	if e.Seq > 0 && len(e.PrevHash) != sha256.Size {
		return fmt.Errorf("%w: prev_hash length %d, want %d", ErrInvalidEntry, len(e.PrevHash), sha256.Size)
	}
	return validateKeyLengths(e)
}

func validateKeyLengths(e Entry) error {
	if len(e.SigningPub) != 0 && len(e.SigningPub) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: signing_pub length %d", ErrInvalidEntry, len(e.SigningPub))
	}
	if len(e.SealingPub) != 0 && len(e.SealingPub) != SealingKeySize {
		return fmt.Errorf("%w: sealing_pub length %d", ErrInvalidEntry, len(e.SealingPub))
	}
	if len(e.RecoveryPub) != 0 && len(e.RecoveryPub) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: recovery_pub length %d", ErrInvalidEntry, len(e.RecoveryPub))
	}
	return nil
}

func validateGenesisFields(e Entry) error {
	if e.Seq != 0 {
		return fmt.Errorf("%w: genesis must have seq 0", ErrInvalidEntry)
	}
	if e.DeviceID == "" || !e.DeviceKind.CanSign() {
		return fmt.Errorf("%w: genesis requires device_id and signing-capable device_kind", ErrInvalidEntry)
	}
	if len(e.SigningPub) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: genesis requires 32-byte signing_pub", ErrInvalidEntry)
	}
	if len(e.RecoveryPub) != 0 {
		return fmt.Errorf("%w: genesis must not set recovery_pub", ErrInvalidEntry)
	}
	return nil
}

func validateAddFields(e Entry) error {
	if e.Seq == 0 {
		return fmt.Errorf("%w: add must have seq > 0", ErrInvalidEntry)
	}
	if e.DeviceID == "" || !isValidDeviceKind(e.DeviceKind) {
		return fmt.Errorf("%w: add requires device_id and valid device_kind", ErrInvalidEntry)
	}
	if len(e.RecoveryPub) != 0 {
		return fmt.Errorf("%w: add must not set recovery_pub", ErrInvalidEntry)
	}
	hasSigning := len(e.SigningPub) == ed25519.PublicKeySize
	isLegacyBrowser := len(e.SigningPub) == 0 && e.DeviceKind == DeviceKindBrowser && len(e.SealingPub) == SealingKeySize
	if !hasSigning && !isLegacyBrowser {
		return fmt.Errorf("%w: add requires signing_pub or legacy browser sealing_pub", ErrInvalidEntry)
	}
	return nil
}

func validateRevokeFields(e Entry) error {
	if e.Seq == 0 {
		return fmt.Errorf("%w: revoke must have seq > 0", ErrInvalidEntry)
	}
	if e.DeviceID == "" {
		return fmt.Errorf("%w: revoke requires device_id", ErrInvalidEntry)
	}
	if e.DeviceKind != "" || e.Label != "" || len(e.SigningPub) != 0 || len(e.SealingPub) != 0 || e.CloudID != "" || len(e.RecoveryPub) != 0 {
		return fmt.Errorf("%w: revoke must leave device attributes and keys empty", ErrInvalidEntry)
	}
	return nil
}

func validateSetRecoveryFields(e Entry) error {
	if e.Seq == 0 {
		return fmt.Errorf("%w: set_recovery must have seq > 0", ErrInvalidEntry)
	}
	if len(e.RecoveryPub) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: set_recovery requires 32-byte recovery_pub", ErrInvalidEntry)
	}
	if e.DeviceID != "" || e.DeviceKind != "" || e.Label != "" || len(e.SigningPub) != 0 || len(e.SealingPub) != 0 || e.CloudID != "" {
		return fmt.Errorf("%w: set_recovery must leave subject fields empty", ErrInvalidEntry)
	}
	return nil
}

func validateSetSealingFields(e Entry) error {
	if e.Seq == 0 {
		return fmt.Errorf("%w: set_sealing must have seq > 0", ErrInvalidEntry)
	}
	if e.DeviceID == "" {
		return fmt.Errorf("%w: set_sealing requires device_id", ErrInvalidEntry)
	}
	if len(e.SealingPub) != SealingKeySize {
		return fmt.Errorf("%w: set_sealing requires %d-byte sealing_pub", ErrInvalidEntry, SealingKeySize)
	}
	if e.DeviceKind != "" || e.Label != "" || len(e.SigningPub) != 0 || e.CloudID != "" || len(e.RecoveryPub) != 0 {
		return fmt.Errorf("%w: set_sealing must leave device attributes and other keys empty", ErrInvalidEntry)
	}
	return nil
}

func validateResetFields(e Entry) error {
	if e.Seq == 0 {
		return fmt.Errorf("%w: reset must have seq > 0", ErrInvalidEntry)
	}
	if e.DeviceID == "" || !e.DeviceKind.CanSign() {
		return fmt.Errorf("%w: reset requires device_id and signing-capable device_kind", ErrInvalidEntry)
	}
	if len(e.SigningPub) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: reset requires 32-byte signing_pub", ErrInvalidEntry)
	}
	if len(e.RecoveryPub) != 0 {
		return fmt.Errorf("%w: reset must not set recovery_pub", ErrInvalidEntry)
	}
	if e.Signer != e.DeviceID {
		return fmt.Errorf("%w: reset must be signed by its own device", ErrInvalidEntry)
	}
	return nil
}
