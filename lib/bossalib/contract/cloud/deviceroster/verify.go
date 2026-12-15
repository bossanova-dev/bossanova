package deviceroster

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"fmt"
	"math"
)

var (
	// ErrEmptyChain reports a chain with no records when no head is pinned.
	ErrEmptyChain = errors.New("deviceroster: empty chain")
	// ErrInvalidEntry reports malformed or structurally invalid entry bytes.
	ErrInvalidEntry = errors.New("deviceroster: invalid entry")
	// ErrUnknownEntryKind reports a non-empty entry kind this verifier does not recognize.
	ErrUnknownEntryKind = errors.New("deviceroster: this machine's boss is older than the device roster and must be upgraded")
	// ErrWrongUserScope reports an entry whose user_scope does not match the expected scope.
	ErrWrongUserScope = errors.New("deviceroster: wrong user scope")
	// ErrBadSequence reports a sequence number that breaks contiguous 0..n-1 ordering.
	ErrBadSequence = errors.New("deviceroster: bad sequence number")
	// ErrBadPrevHash reports a prev_hash that does not match the preceding entry hash.
	ErrBadPrevHash = errors.New("deviceroster: bad prev_hash")
	// ErrBadSignature reports a missing, wrong-length, or invalid Ed25519 signature.
	ErrBadSignature = errors.New("deviceroster: bad signature")
	// ErrInvalidGenesis reports a malformed or non-self-signed genesis entry.
	ErrInvalidGenesis = errors.New("deviceroster: invalid genesis entry")
	// ErrUnauthorizedSigner reports a signer that is unknown or lacks a signing key.
	ErrUnauthorizedSigner = errors.New("deviceroster: unauthorized signer")
	// ErrSignerRevoked reports an entry signed by a device that was revoked earlier.
	ErrSignerRevoked = errors.New("deviceroster: signer is revoked")
	// ErrRecoveryNotAllowed reports a non-add entry signed with the recovery signer.
	ErrRecoveryNotAllowed = errors.New("deviceroster: recovery signer is only allowed for add entries")
	// ErrNoRecoveryKey reports a recovery-signed add before any set_recovery entry.
	ErrNoRecoveryKey = errors.New("deviceroster: no recovery key configured")
	// ErrDeviceIDMismatch reports a subject device_id that does not match its public key.
	ErrDeviceIDMismatch = errors.New("deviceroster: device_id does not match public key")
	// ErrDuplicateDevice reports an attempt to add an already-known (active or revoked) device ID.
	ErrDuplicateDevice = errors.New("deviceroster: duplicate device_id")
	// ErrDuplicateCloudID reports an attempt to add a device whose cloud_id is already active.
	ErrDuplicateCloudID = errors.New("deviceroster: duplicate active cloud_id")
	// ErrDeviceNotFound reports an attempt to revoke a device that is not on the roster.
	ErrDeviceNotFound = errors.New("deviceroster: device not found")
	// ErrAlreadyRevoked reports an attempt to revoke a device that is already revoked.
	ErrAlreadyRevoked = errors.New("deviceroster: device already revoked")
	// ErrSealingKeyAlreadySet reports a set_sealing entry for a device that already has a sealing key.
	ErrSealingKeyAlreadySet = errors.New("deviceroster: device already has a sealing key")
	// ErrRollback reports a chain that is shorter than, or forks from, the pinned head.
	ErrRollback = errors.New("deviceroster: chain rolls back or forks from pinned head")
)

// Device is the projected state of a device on a verified roster.
type Device struct {
	ID         string
	Kind       DeviceKind
	Label      string
	SigningPub ed25519.PublicKey
	SealingPub []byte
	CloudID    string
	Active     bool
	// Pending marks a device added by, or after, a reset the verifier's pinned
	// head has not trusted yet. A pending device is never Active, so it can
	// never sign, wrap, admit or approve until a person re-trusts the reset.
	Pending    bool
	AddedSeq   uint64
	RevokedSeq *uint64
}

// CanSign reports whether this device is active, holds an Ed25519 signing key,
// and has a device kind permitted to sign.
func (d Device) CanSign() bool {
	return d.Active && d.Kind.CanSign() && len(d.SigningPub) == ed25519.PublicKeySize
}

// CanSignCommands reports whether this device is active, holds an Ed25519
// signing key, and has a device kind permitted to sign daemon commands.
func (d Device) CanSignCommands() bool {
	return d.Active && d.Kind.CanSignCommands() && len(d.SigningPub) == ed25519.PublicKeySize
}

// Roster is the verified projection of a user's signed device roster chain.
type Roster struct {
	userScope     string
	genesisHash   [32]byte
	head          Head
	order         []string
	byID          map[string]*Device
	activeCloudID map[string]string
	recoveryKey   ed25519.PublicKey
	resets        []Reset
	trustedHead   Head
}

// UserScope returns the user scope this roster was verified against.
func (r *Roster) UserScope() string {
	return r.userScope
}

// GenesisHash returns the SHA-256 hash of the genesis (seq 0) entry in the roster.
func (r *Roster) GenesisHash() [32]byte {
	return r.genesisHash
}

// Head returns the sequence number and hash of the final entry in the roster.
func (r *Roster) Head() Head {
	return r.head
}

// Devices returns all devices (active and revoked) ordered by AddedSeq.
func (r *Roster) Devices() []Device {
	out := make([]Device, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, cloneDevice(*r.byID[id]))
	}
	return out
}

// Active returns the device with the given ID if it is currently active.
func (r *Roster) Active(id string) (Device, bool) {
	dev, ok := r.byID[id]
	if !ok || !dev.Active {
		return Device{}, false
	}
	return cloneDevice(*dev), true
}

// ByCloudID returns the currently active device bound to cloudID, if any.
func (r *Roster) ByCloudID(cloudID string) (Device, bool) {
	if cloudID == "" {
		return Device{}, false
	}
	id, ok := r.activeCloudID[cloudID]
	if !ok {
		return Device{}, false
	}
	return r.Active(id)
}

// RecoveryKey returns a copy of the latest configured recovery public key, or nil if unset.
func (r *Roster) RecoveryKey() ed25519.PublicKey {
	return ed25519.PublicKey(cloneBytes(r.recoveryKey))
}

// Verify replays and cryptographically verifies a full roster chain for userScope.
// When pinned is non-nil, the chain must contain pinned.Hash at pinned.Seq or
// Verify returns ErrRollback.
func Verify(userScope string, records []Record, pinned *Head) (*Roster, error) {
	if userScope == "" {
		return nil, fmt.Errorf("%w: empty user scope", ErrWrongUserScope)
	}
	if len(records) == 0 {
		if pinned != nil {
			return nil, fmt.Errorf("%w: empty chain below pinned seq %d", ErrRollback, pinned.Seq)
		}
		return nil, ErrEmptyChain
	}

	state := &verifyState{
		byID:          make(map[string]*Device, len(records)),
		activeCloudID: make(map[string]string, len(records)),
		pinned:        pinned,
		pinnedMatched: pinned == nil,
	}
	var genesisHash [32]byte
	var prevHash [32]byte

	for i, rec := range records {
		seq := uint64(i)
		entry, err := decodeAndCheckLink(userScope, seq, prevHash, rec)
		if err != nil {
			return nil, err
		}
		entryHash := EntryHash(rec.Entry)
		if err := state.apply(userScope, records, entry, rec, entryHash); err != nil {
			return nil, err
		}
		if !state.pending {
			state.trustedHead = Head{Seq: seq, Hash: entryHash}
		}
		if seq == 0 {
			genesisHash = entryHash
		}
		if pinned != nil && seq == pinned.Seq {
			if entryHash != pinned.Hash {
				return nil, fmt.Errorf("%w: hash mismatch at pinned seq %d", ErrRollback, pinned.Seq)
			}
			state.pinnedMatched = true
		}
		prevHash = entryHash
	}
	if !state.pinnedMatched {
		return nil, fmt.Errorf("%w: chain head %d is below pinned seq %d", ErrRollback, len(records)-1, pinned.Seq)
	}

	return &Roster{
		userScope:     userScope,
		genesisHash:   genesisHash,
		head:          Head{Seq: uint64(len(records) - 1), Hash: prevHash},
		order:         state.order,
		byID:          state.byID,
		activeCloudID: state.activeCloudID,
		recoveryKey:   state.recoveryKey,
		resets:        state.resets,
		trustedHead:   state.trustedHead,
	}, nil
}

// CheckNext performs a structural append check without holding or verifying any keys.
// It checks entry decoding, 64-byte signature length, userScope, contiguous sequence
// ordering, genesis/non-genesis kind placement, and prev_hash linkage. It never claims
// that record.Signature is cryptographically valid.
func CheckNext(userScope string, prev *Head, record Record) (Head, Entry, error) {
	if userScope == "" {
		return Head{}, Entry{}, fmt.Errorf("%w: empty user scope", ErrWrongUserScope)
	}
	entry, err := decodeRaw(record.Entry)
	if err != nil {
		return Head{}, Entry{}, err
	}
	if len(record.Signature) != ed25519.SignatureSize {
		return Head{}, Entry{}, fmt.Errorf("%w: signature length %d, want %d", ErrBadSignature, len(record.Signature), ed25519.SignatureSize)
	}
	if entry.UserScope != userScope {
		return Head{}, Entry{}, fmt.Errorf("%w: entry scope %q, want %q", ErrWrongUserScope, entry.UserScope, userScope)
	}
	if err := checkNextLink(prev, entry); err != nil {
		return Head{}, Entry{}, err
	}
	if !isKnownKind(entry.Kind) {
		return Head{}, Entry{}, fmt.Errorf("%w: unknown kind %q", ErrUnknownEntryKind, entry.Kind)
	}
	return Head{Seq: entry.Seq, Hash: EntryHash(record.Entry)}, entry, nil
}

func checkNextLink(prev *Head, entry Entry) error {
	if prev == nil {
		if entry.Seq != 0 {
			return fmt.Errorf("%w: first entry has seq %d, want 0", ErrBadSequence, entry.Seq)
		}
		if entry.Kind != KindGenesis {
			return fmt.Errorf("%w: first entry must be genesis", ErrInvalidGenesis)
		}
		if len(entry.PrevHash) != 0 {
			return fmt.Errorf("%w: genesis prev_hash must be empty", ErrBadPrevHash)
		}
		return nil
	}
	if prev.Seq == math.MaxUint64 || entry.Seq != prev.Seq+1 {
		return fmt.Errorf("%w: entry seq %d, want %d", ErrBadSequence, entry.Seq, prev.Seq+1)
	}
	if entry.Kind == KindGenesis {
		return fmt.Errorf("%w: unexpected genesis at seq %d", ErrInvalidGenesis, entry.Seq)
	}
	if !bytes.Equal(entry.PrevHash, prev.Hash[:]) {
		return fmt.Errorf("%w: prev_hash mismatch at seq %d", ErrBadPrevHash, entry.Seq)
	}
	return nil
}

func decodeAndCheckLink(userScope string, seq uint64, prevHash [32]byte, rec Record) (Entry, error) {
	entry, err := decodeRaw(rec.Entry)
	if err != nil {
		return Entry{}, err
	}
	if entry.UserScope != userScope {
		return Entry{}, fmt.Errorf("%w: seq %d has scope %q, want %q", ErrWrongUserScope, seq, entry.UserScope, userScope)
	}
	if entry.Seq != seq {
		return Entry{}, fmt.Errorf("%w: got seq %d, want %d", ErrBadSequence, entry.Seq, seq)
	}
	if seq == 0 && len(entry.PrevHash) != 0 {
		return Entry{}, fmt.Errorf("%w: genesis prev_hash must be empty", ErrBadPrevHash)
	}
	if seq > 0 && !bytes.Equal(entry.PrevHash, prevHash[:]) {
		return Entry{}, fmt.Errorf("%w: prev_hash mismatch at seq %d", ErrBadPrevHash, seq)
	}
	if len(rec.Signature) != ed25519.SignatureSize {
		return Entry{}, fmt.Errorf("%w: signature length %d at seq %d", ErrBadSignature, len(rec.Signature), seq)
	}
	return entry, nil
}

type verifyState struct {
	order         []string
	byID          map[string]*Device
	activeCloudID map[string]string
	recoveryKey   ed25519.PublicKey
	pinned        *Head
	pinnedMatched bool
	// pending is set by the first reset past the pinned head and stays set:
	// everything that reset and later entries add is pending.
	pending bool
	// untrustedRecoveryKey holds a recovery key set while pending, so the
	// chain still verifies structurally without trusting the key.
	untrustedRecoveryKey ed25519.PublicKey
	resets               []Reset
	trustedHead          Head
}

func (s *verifyState) apply(userScope string, records []Record, entry Entry, rec Record, entryHash [32]byte) error {
	switch entry.Kind {
	case KindGenesis:
		return s.applyGenesis(entry, rec)
	case KindAdd:
		return s.applyAdd(entry, rec)
	case KindRevoke:
		return s.applyRevoke(entry, rec)
	case KindSetRecovery:
		return s.applySetRecovery(entry, rec)
	case KindSetSealing:
		return s.applySetSealing(entry, rec)
	case KindReset:
		return s.applyReset(entry, rec, entryHash)
	case "":
		return fmt.Errorf("%w: empty kind", ErrInvalidEntry)
	default:
		return s.applyUnknown(userScope, records, entry, rec, entryHash)
	}
}

func verifyPinnedReachable(userScope string, records []Record, fromSeq uint64, fromHash [32]byte, pinned Head) error {
	if uint64(len(records)) <= pinned.Seq {
		return fmt.Errorf("%w: chain head %d is below pinned seq %d", ErrRollback, len(records)-1, pinned.Seq)
	}
	curHash := fromHash
	for seq := fromSeq + 1; seq <= pinned.Seq; seq++ {
		if _, err := decodeAndCheckLink(userScope, seq, curHash, records[seq]); err != nil {
			return err
		}
		curHash = EntryHash(records[seq].Entry)
	}
	if curHash != pinned.Hash {
		return fmt.Errorf("%w: hash mismatch at pinned seq %d", ErrRollback, pinned.Seq)
	}
	return nil
}

func (s *verifyState) applyUnknown(userScope string, records []Record, entry Entry, rec Record, entryHash [32]byte) error {
	if entry.Seq == 0 {
		return fmt.Errorf("%w: first entry must be genesis", ErrInvalidGenesis)
	}
	if s.pinned != nil && !s.pinnedMatched {
		if err := verifyPinnedReachable(userScope, records, entry.Seq, entryHash, *s.pinned); err != nil {
			return err
		}
	}
	if s.pending {
		return fmt.Errorf("%w: cannot classify unknown entry kind under untrusted pending reset at seq %d", ErrUnauthorizedSigner, entry.Seq)
	}
	verifyKey, err := s.resolveTrustedActiveDeviceSigner(entry.Signer)
	if err != nil {
		return err
	}
	if !ed25519.Verify(verifyKey, rec.Entry, rec.Signature) {
		return fmt.Errorf("%w: entry signature invalid at seq %d", ErrBadSignature, entry.Seq)
	}
	return fmt.Errorf("%w: unknown kind %q", ErrUnknownEntryKind, entry.Kind)
}

func (s *verifyState) applyGenesis(entry Entry, rec Record) error {
	if entry.Seq != 0 {
		return fmt.Errorf("%w: genesis at non-zero seq %d", ErrInvalidGenesis, entry.Seq)
	}
	wantID, err := DeviceID(entry.SigningPub)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidGenesis, err)
	}
	if entry.Signer != entry.DeviceID {
		return fmt.Errorf("%w: genesis signer %q must equal subject %q", ErrInvalidGenesis, entry.Signer, entry.DeviceID)
	}
	if !ed25519.Verify(entry.SigningPub, rec.Entry, rec.Signature) {
		return fmt.Errorf("%w: genesis signature invalid", ErrBadSignature)
	}
	if entry.DeviceID != wantID {
		return fmt.Errorf("%w: got %q, want %q", ErrDeviceIDMismatch, entry.DeviceID, wantID)
	}
	return s.recordDevice(entry)
}

func (s *verifyState) applyAdd(entry Entry, rec Record) error {
	verifyKey, err := s.resolveAddSigner(entry.Signer)
	if err != nil {
		return err
	}
	if !ed25519.Verify(verifyKey, rec.Entry, rec.Signature) {
		return fmt.Errorf("%w: add signature invalid at seq %d", ErrBadSignature, entry.Seq)
	}
	wantID, err := expectedSubjectID(entry)
	if err != nil {
		return err
	}
	if entry.DeviceID != wantID {
		return fmt.Errorf("%w: got %q, want %q", ErrDeviceIDMismatch, entry.DeviceID, wantID)
	}
	return s.recordDevice(entry)
}

func (s *verifyState) applyRevoke(entry Entry, rec Record) error {
	verifyKey, err := s.resolveActiveDeviceSigner(entry.Signer)
	if err != nil {
		return err
	}
	if !ed25519.Verify(verifyKey, rec.Entry, rec.Signature) {
		return fmt.Errorf("%w: revoke signature invalid at seq %d", ErrBadSignature, entry.Seq)
	}
	target, ok := s.byID[entry.DeviceID]
	if !ok {
		return fmt.Errorf("%w: %q", ErrDeviceNotFound, entry.DeviceID)
	}
	if !target.Active && !target.Pending {
		return fmt.Errorf("%w: %q", ErrAlreadyRevoked, entry.DeviceID)
	}
	s.revokeDevice(target, entry.Seq)
	return nil
}

func (s *verifyState) revokeDevice(target *Device, seq uint64) {
	revSeq := seq
	target.Active = false
	target.Pending = false
	target.RevokedSeq = &revSeq
	if target.CloudID != "" {
		delete(s.activeCloudID, target.CloudID)
	}
}

func (s *verifyState) applySetRecovery(entry Entry, rec Record) error {
	verifyKey, err := s.resolveActiveDeviceSigner(entry.Signer)
	if err != nil {
		return err
	}
	if !ed25519.Verify(verifyKey, rec.Entry, rec.Signature) {
		return fmt.Errorf("%w: set_recovery signature invalid at seq %d", ErrBadSignature, entry.Seq)
	}
	if s.pending {
		s.untrustedRecoveryKey = ed25519.PublicKey(cloneBytes(entry.RecoveryPub))
		return nil
	}
	s.recoveryKey = ed25519.PublicKey(cloneBytes(entry.RecoveryPub))
	return nil
}

// applySetSealing enforces the one authority rule for publishing a missing
// sealing key: the subject device signs for itself, it is active and able to
// sign, and its entry has no sealing key yet. The device keeps its ID and AddedSeq.
func (s *verifyState) applySetSealing(entry Entry, rec Record) error {
	verifyKey, err := s.resolveActiveDeviceSigner(entry.Signer)
	if err != nil {
		return err
	}
	if !ed25519.Verify(verifyKey, rec.Entry, rec.Signature) {
		return fmt.Errorf("%w: set_sealing signature invalid at seq %d", ErrBadSignature, entry.Seq)
	}
	if entry.Signer != entry.DeviceID {
		return fmt.Errorf("%w: set_sealing for %q signed by %q", ErrUnauthorizedSigner, entry.DeviceID, entry.Signer)
	}
	target := s.byID[entry.DeviceID]
	if len(target.SealingPub) != 0 {
		return fmt.Errorf("%w: %q", ErrSealingKeyAlreadySet, entry.DeviceID)
	}
	target.SealingPub = cloneBytes(entry.SealingPub)
	return nil
}

func (s *verifyState) resolveAddSigner(signer string) (ed25519.PublicKey, error) {
	if signer == RecoverySigner {
		key := s.recoveryKey
		if len(key) == 0 {
			key = s.untrustedRecoveryKey
		}
		if len(key) != ed25519.PublicKeySize {
			return nil, ErrNoRecoveryKey
		}
		return key, nil
	}
	return s.resolveActiveDeviceSigner(signer)
}

func (s *verifyState) resolveActiveDeviceSigner(signer string) (ed25519.PublicKey, error) {
	return s.resolveDeviceSigner(signer, true)
}

func (s *verifyState) resolveTrustedActiveDeviceSigner(signer string) (ed25519.PublicKey, error) {
	return s.resolveDeviceSigner(signer, false)
}

func (s *verifyState) resolveDeviceSigner(signer string, allowPending bool) (ed25519.PublicKey, error) {
	if signer == RecoverySigner {
		return nil, ErrRecoveryNotAllowed
	}
	dev, ok := s.byID[signer]
	if !ok {
		return nil, fmt.Errorf("%w: unknown signer %q", ErrUnauthorizedSigner, signer)
	}
	if dev.Pending && !allowPending {
		return nil, fmt.Errorf("%w: pending signer %q cannot authorize entry", ErrUnauthorizedSigner, signer)
	}
	// A pending signer only keeps structural verification going past an
	// untrusted reset; everything it signs is pending too.
	if !dev.Active && !dev.Pending {
		return nil, fmt.Errorf("%w: %q", ErrSignerRevoked, signer)
	}
	if !dev.Kind.CanSign() {
		return nil, fmt.Errorf("%w: device kind %q cannot sign", ErrUnauthorizedSigner, dev.Kind)
	}
	if len(dev.SigningPub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: legacy device %q cannot sign", ErrUnauthorizedSigner, signer)
	}
	return dev.SigningPub, nil
}

func (s *verifyState) recordDevice(entry Entry) error {
	if _, exists := s.byID[entry.DeviceID]; exists {
		return fmt.Errorf("%w: %q", ErrDuplicateDevice, entry.DeviceID)
	}
	if entry.CloudID != "" {
		if _, exists := s.activeCloudID[entry.CloudID]; exists {
			return fmt.Errorf("%w: %q", ErrDuplicateCloudID, entry.CloudID)
		}
	}
	dev := &Device{
		ID:         entry.DeviceID,
		Kind:       entry.DeviceKind,
		Label:      entry.Label,
		SigningPub: ed25519.PublicKey(cloneBytes(entry.SigningPub)),
		SealingPub: cloneBytes(entry.SealingPub),
		CloudID:    entry.CloudID,
		Active:     !s.pending,
		Pending:    s.pending,
		AddedSeq:   entry.Seq,
	}
	s.order = append(s.order, entry.DeviceID)
	s.byID[entry.DeviceID] = dev
	if entry.CloudID != "" {
		s.activeCloudID[entry.CloudID] = entry.DeviceID
	}
	return nil
}

func expectedSubjectID(entry Entry) (string, error) {
	if len(entry.SigningPub) == ed25519.PublicKeySize {
		return DeviceID(entry.SigningPub)
	}
	if len(entry.SigningPub) == 0 && entry.DeviceKind == DeviceKindBrowser && len(entry.SealingPub) == SealingKeySize {
		return LegacyDeviceID(entry.SealingPub)
	}
	return "", fmt.Errorf("%w: invalid subject key configuration", ErrInvalidEntry)
}

func cloneDevice(d Device) Device {
	out := d
	out.SigningPub = ed25519.PublicKey(cloneBytes(d.SigningPub))
	out.SealingPub = cloneBytes(d.SealingPub)
	if d.RevokedSeq != nil {
		v := *d.RevokedSeq
		out.RevokedSeq = &v
	}
	return out
}
