// Package orgroster defines the pure, shared cryptographic contract for
// per-organization Bossanova member rosters: canonical signed entries,
// hash-chained verification against per-user device rosters, and rollback/fork
// defence via pinned heads.
//
// This package performs no I/O, reads no clock (timestamps are caller-supplied),
// and holds no mutable package-level state. It reuses deviceroster's framing
// contract: a NUL-terminated ASCII domain separator followed by uint32
// big-endian length-prefixed fields.
package orgroster

import (
	"bytes"
	"cmp"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/recurser/bossalib/contract/cloud/deviceroster"
)

const (
	// MemberDeviceRevocationHeader advertises cross-member device revocation notifications.
	MemberDeviceRevocationHeader = "Bossanova-Member-Device-Revocations"

	// DomainEntry separates canonical org roster entry encodings.
	DomainEntry = "bossanova org roster v1\x00"

	// EntryVersion is the current canonical org roster entry format version.
	EntryVersion uint8 = 1

	entryFieldCount = 11
)

// EntryKind identifies the operation an org roster entry performs.
type EntryKind string

const (
	KindFound        EntryKind = "found"
	KindAddMember    EntryKind = "add_member"
	KindSetRole      EntryKind = "set_role"
	KindRemoveMember EntryKind = "remove_member"
	// KindRefound re-founds the roster of an organization whose only member
	// reset their device roster. See refound.go.
	KindRefound EntryKind = "refound"
)

// Role identifies a member's authorization level in an organization.
type Role string

const (
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
)

// Subject identifies the member affected by an org roster entry.
type Subject struct {
	UserID     string
	Role       Role
	RosterRoot []byte
}

// Entry is the decoded form of a single org roster log entry.
type Entry struct {
	Version        uint8
	OrganizationID string
	Seq            uint64
	PrevHash       []byte
	Kind           EntryKind
	Subject        Subject
	CreatedAt      uint64
	SignerUserID   string
	SignerDeviceID string
}

// Record pairs a canonical encoded entry with its detached Ed25519 signature.
type Record struct {
	Entry     []byte
	Signature []byte
}

// Head identifies a specific position and entry hash in the org roster chain.
type Head struct {
	Seq  uint64
	Hash [32]byte
}

// Member is the projected state of an active member on a verified org roster.
type Member struct {
	UserID     string
	Role       Role
	RosterRoot [32]byte
}

// UserRosters resolves a locally verified per-user device roster pinned to rosterRoot.
type UserRosters interface {
	UserRoster(userID string, rosterRoot [32]byte) (*deviceroster.Roster, error)
}

// UserRostersFunc adapts a function to the UserRosters interface.
type UserRostersFunc func(userID string, rosterRoot [32]byte) (*deviceroster.Roster, error)

// UserRoster calls f(userID, rosterRoot), returning ErrRosterUnavailable if f is nil.
func (f UserRostersFunc) UserRoster(userID string, rosterRoot [32]byte) (*deviceroster.Roster, error) {
	if f == nil {
		return nil, ErrRosterUnavailable
	}
	return f(userID, rosterRoot)
}

var (
	// ErrEmptyChain reports a chain with no records when no head is pinned.
	ErrEmptyChain = errors.New("orgroster: empty chain")
	// ErrInvalidEntry reports malformed or structurally invalid entry bytes.
	ErrInvalidEntry = errors.New("orgroster: invalid entry")
	// ErrUnknownEntryKind reports a non-empty entry kind this verifier does not recognize.
	ErrUnknownEntryKind = errors.New("orgroster: this machine's boss is older than the organization roster and must be upgraded")
	// ErrWrongOrganization reports an entry whose organization_id does not match the expected organization.
	ErrWrongOrganization = errors.New("orgroster: wrong organization")
	// ErrBadSequence reports a sequence number that breaks contiguous 0..n-1 ordering.
	ErrBadSequence = errors.New("orgroster: bad sequence number")
	// ErrBadPrevHash reports a prev_hash that does not match the preceding entry hash.
	ErrBadPrevHash = errors.New("orgroster: bad prev_hash")
	// ErrBadSignature reports a missing, wrong-length, or invalid Ed25519 signature.
	ErrBadSignature = errors.New("orgroster: bad signature")
)

var (
	// ErrInvalidFound reports a malformed or non-self-founded genesis entry.
	ErrInvalidFound = errors.New("orgroster: invalid found entry")
	// ErrUnauthorizedSigner reports an outsider signer, unknown signer device, or device lacking a signing key.
	ErrUnauthorizedSigner = errors.New("orgroster: unauthorized signer")
	// ErrSignerNotAdmin reports an entry signed by an active member who is not an admin.
	ErrSignerNotAdmin = errors.New("orgroster: signer is not an admin")
	// ErrSignerRemoved reports an entry signed by a user who was previously removed from the organization.
	ErrSignerRemoved = errors.New("orgroster: signer was removed")
	// ErrSignerDeviceRevoked reports an entry signed by a device revoked on the signer's device roster.
	ErrSignerDeviceRevoked = errors.New("orgroster: signer device is revoked")
	// ErrRosterUnavailable reports that a signer's verified per-user device roster could not be loaded.
	ErrRosterUnavailable = errors.New("orgroster: user device roster unavailable")
)

var (
	// ErrMemberAlreadyExists reports an add_member entry for a user who is already an active member.
	ErrMemberAlreadyExists = errors.New("orgroster: member already exists")
	// ErrMemberNotFound reports a set_role or remove_member entry for a non-active user.
	ErrMemberNotFound = errors.New("orgroster: member not found")
	// ErrLastAdmin reports an attempt to remove or demote the last remaining admin.
	ErrLastAdmin = errors.New("orgroster: cannot remove or demote last admin")
	// ErrRollback reports a chain that does not reach the pinned head sequence.
	ErrRollback = errors.New("orgroster: chain rolls back below pinned head")
	// ErrFork reports a chain whose entry at pinned.Seq does not match pinned.Hash.
	ErrFork = errors.New("orgroster: chain forks from pinned head")
)

// VerificationError describes a failure during org roster verification, naming
// the failing sentinel rule, the sequence number, and any underlying cause.
type VerificationError struct {
	Seq    uint64
	Err    error
	Cause  error
	Detail string
}

// Error formats the verification failure with sequence number and detail.
func (e *VerificationError) Error() string {
	base := "orgroster: verification failed"
	if e.Err != nil {
		base = e.Err.Error()
	}
	if e.Detail != "" {
		base = fmt.Sprintf("%s (seq %d: %s)", base, e.Seq, e.Detail)
	} else {
		base = fmt.Sprintf("%s (seq %d)", base, e.Seq)
	}
	if e.Cause != nil {
		return fmt.Sprintf("%s: %v", base, e.Cause)
	}
	return base
}

// Unwrap exposes the sentinel error and optional underlying cause to errors.Is and errors.As.
func (e *VerificationError) Unwrap() []error {
	switch {
	case e.Err != nil && e.Cause != nil:
		return []error{e.Err, e.Cause}
	case e.Err != nil:
		return []error{e.Err}
	case e.Cause != nil:
		return []error{e.Cause}
	default:
		return nil
	}
}

// Roster is the verified projection of an organization's signed member roster chain.
type Roster struct {
	organizationID string
	head           Head
	members        map[string]Member
	refound        *Refound
}

// OrganizationID returns the organization identifier bound to this roster.
func (r *Roster) OrganizationID() string {
	return r.organizationID
}

// Head returns the sequence number and hash of the final entry in the roster.
func (r *Roster) Head() Head {
	return r.head
}

// Role returns the active role and pinned device-roster root for userID.
func (r *Roster) Role(userID string) (Role, [32]byte, bool) {
	m, ok := r.members[userID]
	if !ok {
		return "", [32]byte{}, false
	}
	return m.Role, m.RosterRoot, true
}

// Members returns all active members sorted by UserID.
func (r *Roster) Members() []Member {
	out := make([]Member, 0, len(r.members))
	for _, m := range r.members {
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b Member) int {
		return cmp.Compare(a.UserID, b.UserID)
	})
	return out
}

// Encode serializes entry into its canonical domain-separated framed bytes.
// A zero Version defaults to EntryVersion; any other non-current version is rejected.
func Encode(entry Entry) ([]byte, error) {
	if entry.Version == 0 {
		entry.Version = EntryVersion
	}
	if err := validateEntry(entry); err != nil {
		return nil, err
	}
	var seqRaw [8]byte
	binary.BigEndian.PutUint64(seqRaw[:], entry.Seq)
	var createdRaw [8]byte
	binary.BigEndian.PutUint64(createdRaw[:], entry.CreatedAt)

	parts := [entryFieldCount][]byte{
		{entry.Version},
		[]byte(entry.OrganizationID),
		seqRaw[:],
		entry.PrevHash,
		[]byte(entry.Kind),
		[]byte(entry.Subject.UserID),
		[]byte(entry.Subject.Role),
		entry.Subject.RosterRoot,
		createdRaw[:],
		[]byte(entry.SignerUserID),
		[]byte(entry.SignerDeviceID),
	}
	total := len(DomainEntry)
	for _, p := range parts {
		total += 4 + len(p)
	}
	out := make([]byte, 0, total)
	out = append(out, DomainEntry...)
	for _, p := range parts {
		out = binary.BigEndian.AppendUint32(out, uint32(len(p)))
		out = append(out, p...)
	}
	return out, nil
}

// decodeRaw parses canonical org roster entry bytes and validates common fields
// (plus operation fields for known kinds), deferring unknown-kind rejection
// until chain linkage and signer authorization are verified.
func decodeRaw(raw []byte) (Entry, error) {
	parts, err := readFramedFields(raw)
	if err != nil {
		return Entry{}, err
	}
	if len(parts[0]) != 1 {
		return Entry{}, fmt.Errorf("%w: version field length %d, want 1", ErrInvalidEntry, len(parts[0]))
	}
	if len(parts[2]) != 8 {
		return Entry{}, fmt.Errorf("%w: seq field length %d, want 8", ErrInvalidEntry, len(parts[2]))
	}
	if len(parts[8]) != 8 {
		return Entry{}, fmt.Errorf("%w: created_at field length %d, want 8", ErrInvalidEntry, len(parts[8]))
	}
	entry := Entry{
		Version:        parts[0][0],
		OrganizationID: string(parts[1]),
		Seq:            binary.BigEndian.Uint64(parts[2]),
		PrevHash:       dupBytes(parts[3]),
		Kind:           EntryKind(parts[4]),
		Subject: Subject{
			UserID:     string(parts[5]),
			Role:       Role(parts[6]),
			RosterRoot: dupBytes(parts[7]),
		},
		CreatedAt:      binary.BigEndian.Uint64(parts[8]),
		SignerUserID:   string(parts[9]),
		SignerDeviceID: string(parts[10]),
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

// Decode strictly parses canonical organization roster entry bytes into an Entry.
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

// Sign encodes entry canonically and signs the resulting bytes with key.
func Sign(entry Entry, key ed25519.PrivateKey) (Record, error) {
	if len(key) != ed25519.PrivateKeySize {
		return Record{}, fmt.Errorf("orgroster: signing private key length %d, want %d", len(key), ed25519.PrivateKeySize)
	}
	canonical, err := Encode(entry)
	if err != nil {
		return Record{}, err
	}
	return Record{
		Entry:     canonical,
		Signature: ed25519.Sign(key, canonical),
	}, nil
}

// EntryHash returns the SHA-256 digest of an entry's canonical encoded bytes.
func EntryHash(canonical []byte) [32]byte {
	return sha256.Sum256(canonical)
}

// Verify replays and cryptographically verifies an organization's member roster chain.
//
// When pinned is non-nil, the chain must reach pinned.Seq and hash-chain cleanly
// to pinned.Hash at pinned.Seq before entries at or below pinned.Seq are replayed
// without re-checking user device rosters or Ed25519 signatures. Every entry with
// seq > pinned.Seq (or every entry when pinned is nil) is fully verified against
// rosters and Ed25519 signatures.
func Verify(organizationID string, records []Record, pinned *Head, rosters UserRosters) (*Roster, error) {
	return verify(organizationID, records, pinned, rosters, false, "")
}

func verify(organizationID string, records []Record, pinned *Head, rosters UserRosters, enforceRefoundSigner bool, trustRefoundBy string) (*Roster, error) {
	if organizationID == "" {
		return nil, &VerificationError{Seq: 0, Err: ErrWrongOrganization, Detail: "empty organization_id"}
	}
	if len(records) == 0 {
		if pinned != nil {
			return nil, &VerificationError{
				Seq:    0,
				Err:    ErrRollback,
				Detail: fmt.Sprintf("empty chain below pinned seq %d", pinned.Seq),
			}
		}
		return nil, &VerificationError{Seq: 0, Err: ErrEmptyChain, Detail: "no records"}
	}

	state := newVerifyState(len(records))
	state.rejectUntrustedRefound = pinned != nil && enforceRefoundSigner
	state.trustRefoundBy = trustRefoundBy
	var prevHash [32]byte
	startSeq := uint64(0)

	if pinned != nil {
		if uint64(len(records)) <= pinned.Seq {
			return nil, &VerificationError{
				Seq:    uint64(len(records)),
				Err:    ErrRollback,
				Detail: fmt.Sprintf("chain length %d does not reach pinned seq %d", len(records), pinned.Seq),
			}
		}
		pinnedEntries, pinnedHash, err := verifyPinnedPrefix(organizationID, records[:pinned.Seq+1], *pinned)
		if err != nil {
			return nil, err
		}
		for _, entry := range pinnedEntries {
			if err := state.apply(entry, Record{}, nil, applyPinnedPrefix); err != nil {
				return nil, err
			}
		}
		prevHash = pinnedHash
		startSeq = pinned.Seq + 1
	}

	// Entries before the latest refound belong to an earlier epoch whose
	// signing devices a reset revoked; they are replayed for their links and
	// rules only, and the refound itself is fully verified.
	epochStart, hasRefound := latestRefound(records, startSeq)
	for seq := startSeq; seq < uint64(len(records)); seq++ {
		rec := records[seq]
		entry, err := decodeAndCheckLink(organizationID, seq, prevHash, rec)
		if err != nil {
			return nil, err
		}
		mode := applyVerify
		if hasRefound && seq < epochStart {
			mode = applyReplayOnly
		}
		if err := state.apply(entry, rec, rosters, mode); err != nil {
			return nil, err
		}
		prevHash = EntryHash(rec.Entry)
		if entry.Kind == KindRefound && mode == applyVerify {
			state.refound = &Refound{
				Seq: seq, Hash: prevHash, CreatedAt: entry.CreatedAt,
				UserID: entry.SignerUserID, DeviceID: entry.SignerDeviceID,
				Pending: pinned != nil && (trustRefoundBy == "" || entry.SignerUserID != trustRefoundBy),
			}
		}
	}

	roster := &Roster{
		organizationID: organizationID,
		head:           Head{Seq: uint64(len(records) - 1), Hash: prevHash},
		members:        state.active,
		refound:        state.refound,
	}
	if state.refound != nil && state.refound.Pending {
		// Nobody is a member of an epoch the verifier has not trusted, so a
		// caller that ignores PendingRefound fails closed.
		roster.members = map[string]Member{}
	}
	return roster, nil
}

func verifyPinnedPrefix(organizationID string, prefix []Record, pinned Head) ([]Entry, [32]byte, error) {
	entries := make([]Entry, len(prefix))
	var prevHash [32]byte
	for i, rec := range prefix {
		seq := uint64(i)
		entry, err := decodeAndCheckLink(organizationID, seq, prevHash, rec)
		if err != nil {
			return nil, [32]byte{}, err
		}
		entries[i] = entry
		prevHash = EntryHash(rec.Entry)
	}
	if prevHash != pinned.Hash {
		return nil, [32]byte{}, &VerificationError{
			Seq:    pinned.Seq,
			Err:    ErrFork,
			Detail: "entry hash at pinned seq does not match pinned hash",
		}
	}
	return entries, prevHash, nil
}

func decodeAndCheckLink(organizationID string, seq uint64, prevHash [32]byte, rec Record) (Entry, error) {
	entry, err := decodeRaw(rec.Entry)
	if err != nil {
		detail := strings.TrimPrefix(err.Error(), ErrInvalidEntry.Error()+": ")
		return Entry{}, &VerificationError{Seq: seq, Err: ErrInvalidEntry, Detail: detail}
	}
	if entry.OrganizationID != organizationID {
		return Entry{}, &VerificationError{
			Seq:    seq,
			Err:    ErrWrongOrganization,
			Detail: fmt.Sprintf("got %q, want %q", entry.OrganizationID, organizationID),
		}
	}
	if entry.Seq != seq {
		return Entry{}, &VerificationError{
			Seq:    seq,
			Err:    ErrBadSequence,
			Detail: fmt.Sprintf("got seq %d, want %d", entry.Seq, seq),
		}
	}
	if seq == 0 && len(entry.PrevHash) != 0 {
		return Entry{}, &VerificationError{Seq: seq, Err: ErrBadPrevHash, Detail: "found prev_hash must be empty"}
	}
	if seq > 0 && !bytes.Equal(entry.PrevHash, prevHash[:]) {
		return Entry{}, &VerificationError{Seq: seq, Err: ErrBadPrevHash, Detail: "prev_hash mismatch"}
	}
	if len(rec.Signature) != ed25519.SignatureSize {
		return Entry{}, &VerificationError{
			Seq:    seq,
			Err:    ErrBadSignature,
			Detail: fmt.Sprintf("signature length %d, want %d", len(rec.Signature), ed25519.SignatureSize),
		}
	}
	return entry, nil
}

type verifyState struct {
	active                 map[string]Member
	removed                map[string]bool
	adminCount             int
	refound                *Refound
	rejectUntrustedRefound bool
	trustRefoundBy         string
}

func newVerifyState(capacity int) *verifyState {
	return &verifyState{
		active:  make(map[string]Member, capacity),
		removed: make(map[string]bool),
	}
}

type applyMode uint8

const (
	applyVerify applyMode = iota
	applyPinnedPrefix
	applyReplayOnly
)

func (s *verifyState) apply(entry Entry, rec Record, rosters UserRosters, mode applyMode) error {
	checkSig := mode == applyVerify
	switch entry.Kind {
	case KindFound:
		return s.applyFound(entry, rec, rosters, checkSig)
	case KindAddMember:
		return s.applyAddMember(entry, rec, rosters, checkSig)
	case KindSetRole:
		return s.applySetRole(entry, rec, rosters, checkSig)
	case KindRemoveMember:
		return s.applyRemoveMember(entry, rec, rosters, checkSig)
	case KindRefound:
		return s.applyRefound(entry, rec, rosters, checkSig)
	case "":
		return &VerificationError{Seq: entry.Seq, Err: ErrInvalidEntry, Detail: "empty kind"}
	default:
		if entry.Seq == 0 {
			return &VerificationError{Seq: entry.Seq, Err: ErrInvalidFound, Detail: "first entry must be found"}
		}
		if s.refound != nil && s.refound.Pending {
			return &VerificationError{Seq: s.refound.Seq, Err: ErrUntrustedRefound, Detail: "re-founded by " + s.refound.UserID}
		}
		if err := s.authorizeAdminSigner(entry, rec, rosters, checkSig); err != nil {
			return err
		}
		if mode == applyReplayOnly {
			return &VerificationError{Seq: entry.Seq, Err: ErrInvalidEntry, Detail: "unverified unknown kind"}
		}
		return &VerificationError{Seq: entry.Seq, Err: ErrUnknownEntryKind, Detail: fmt.Sprintf("unknown kind %q", entry.Kind)}
	}
}

func (s *verifyState) applyFound(entry Entry, rec Record, rosters UserRosters, checkSig bool) error {
	if entry.Seq != 0 {
		return &VerificationError{Seq: entry.Seq, Err: ErrInvalidFound, Detail: "found must be at seq 0"}
	}
	if entry.Subject.Role != RoleAdmin {
		return &VerificationError{Seq: entry.Seq, Err: ErrInvalidFound, Detail: "founder role must be admin"}
	}
	if entry.SignerUserID != entry.Subject.UserID {
		return &VerificationError{
			Seq:    entry.Seq,
			Err:    ErrInvalidFound,
			Detail: fmt.Sprintf("founder signer %q must equal subject %q", entry.SignerUserID, entry.Subject.UserID),
		}
	}
	var root [32]byte
	copy(root[:], entry.Subject.RosterRoot)
	if checkSig {
		if _, _, err := verifySignerDevice(entry.Seq, rosters, entry.SignerUserID, root, entry.SignerDeviceID, rec); err != nil {
			return err
		}
	}
	s.active[entry.Subject.UserID] = Member{
		UserID:     entry.Subject.UserID,
		Role:       RoleAdmin,
		RosterRoot: root,
	}
	s.adminCount = 1
	return nil
}

func (s *verifyState) applyAddMember(entry Entry, rec Record, rosters UserRosters, checkSig bool) error {
	if err := s.authorizeAdminSigner(entry, rec, rosters, checkSig); err != nil {
		return err
	}
	if _, exists := s.active[entry.Subject.UserID]; exists {
		return &VerificationError{
			Seq:    entry.Seq,
			Err:    ErrMemberAlreadyExists,
			Detail: fmt.Sprintf("user %q is already active", entry.Subject.UserID),
		}
	}
	var root [32]byte
	copy(root[:], entry.Subject.RosterRoot)
	s.active[entry.Subject.UserID] = Member{
		UserID:     entry.Subject.UserID,
		Role:       entry.Subject.Role,
		RosterRoot: root,
	}
	delete(s.removed, entry.Subject.UserID)
	if entry.Subject.Role == RoleAdmin {
		s.adminCount++
	}
	return nil
}

func (s *verifyState) applySetRole(entry Entry, rec Record, rosters UserRosters, checkSig bool) error {
	if err := s.authorizeAdminSigner(entry, rec, rosters, checkSig); err != nil {
		return err
	}
	member, ok := s.active[entry.Subject.UserID]
	if !ok {
		return &VerificationError{
			Seq:    entry.Seq,
			Err:    ErrMemberNotFound,
			Detail: fmt.Sprintf("user %q is not an active member", entry.Subject.UserID),
		}
	}
	if member.Role == RoleAdmin && entry.Subject.Role == RoleMember {
		if s.adminCount <= 1 {
			return &VerificationError{
				Seq:    entry.Seq,
				Err:    ErrLastAdmin,
				Detail: fmt.Sprintf("cannot demote last admin %q", entry.Subject.UserID),
			}
		}
		s.adminCount--
	} else if member.Role == RoleMember && entry.Subject.Role == RoleAdmin {
		s.adminCount++
	}
	member.Role = entry.Subject.Role
	s.active[entry.Subject.UserID] = member
	return nil
}

func (s *verifyState) applyRemoveMember(entry Entry, rec Record, rosters UserRosters, checkSig bool) error {
	if err := s.authorizeAdminSigner(entry, rec, rosters, checkSig); err != nil {
		return err
	}
	member, ok := s.active[entry.Subject.UserID]
	if !ok {
		return &VerificationError{
			Seq:    entry.Seq,
			Err:    ErrMemberNotFound,
			Detail: fmt.Sprintf("user %q is not an active member", entry.Subject.UserID),
		}
	}
	if member.Role == RoleAdmin {
		if s.adminCount <= 1 {
			return &VerificationError{
				Seq:    entry.Seq,
				Err:    ErrLastAdmin,
				Detail: fmt.Sprintf("cannot remove last admin %q", entry.Subject.UserID),
			}
		}
		s.adminCount--
	}
	delete(s.active, entry.Subject.UserID)
	s.removed[entry.Subject.UserID] = true
	return nil
}

func (s *verifyState) authorizeAdminSigner(entry Entry, rec Record, rosters UserRosters, checkSig bool) error {
	signer, ok := s.active[entry.SignerUserID]
	if !ok {
		if s.removed[entry.SignerUserID] {
			return &VerificationError{
				Seq:    entry.Seq,
				Err:    ErrSignerRemoved,
				Detail: fmt.Sprintf("signer %q was removed", entry.SignerUserID),
			}
		}
		return &VerificationError{
			Seq:    entry.Seq,
			Err:    ErrUnauthorizedSigner,
			Detail: fmt.Sprintf("unknown signer %q", entry.SignerUserID),
		}
	}
	if signer.Role != RoleAdmin {
		return &VerificationError{
			Seq:    entry.Seq,
			Err:    ErrSignerNotAdmin,
			Detail: fmt.Sprintf("signer %q holds role %q", entry.SignerUserID, signer.Role),
		}
	}
	if !checkSig {
		return nil
	}
	_, _, err := verifySignerDevice(entry.Seq, rosters, entry.SignerUserID, signer.RosterRoot, entry.SignerDeviceID, rec)
	return err
}

// verifySignerDevice checks rec was signed by deviceID, an active signing
// device on userID's roster pinned to rosterRoot, and returns both.
func verifySignerDevice(seq uint64, rosters UserRosters, userID string, rosterRoot [32]byte, deviceID string, rec Record) (*deviceroster.Roster, deviceroster.Device, error) {
	if rosters == nil {
		return nil, deviceroster.Device{}, &VerificationError{Seq: seq, Err: ErrRosterUnavailable, Detail: "user roster resolver is nil"}
	}
	userRoster, err := rosters.UserRoster(userID, rosterRoot)
	if err != nil {
		return nil, deviceroster.Device{}, &VerificationError{
			Seq:    seq,
			Err:    ErrRosterUnavailable,
			Cause:  err,
			Detail: fmt.Sprintf("user %q roster lookup failed", userID),
		}
	}
	if userRoster == nil {
		return nil, deviceroster.Device{}, &VerificationError{
			Seq:    seq,
			Err:    ErrRosterUnavailable,
			Detail: fmt.Sprintf("user %q roster returned nil", userID),
		}
	}
	if userRoster.UserScope() != userID {
		return nil, deviceroster.Device{}, &VerificationError{
			Seq:    seq,
			Err:    ErrRosterUnavailable,
			Detail: fmt.Sprintf("user %q roster has scope %q", userID, userRoster.UserScope()),
		}
	}
	if userRoster.GenesisHash() != rosterRoot {
		return nil, deviceroster.Device{}, &VerificationError{
			Seq:    seq,
			Err:    ErrRosterUnavailable,
			Detail: fmt.Sprintf("user %q roster genesis hash mismatch", userID),
		}
	}
	dev, ok := userRoster.Active(deviceID)
	if !ok {
		for _, d := range userRoster.Devices() {
			if d.ID == deviceID && d.Pending {
				return nil, deviceroster.Device{}, &VerificationError{
					Seq:    seq,
					Err:    ErrUnauthorizedSigner,
					Detail: fmt.Sprintf("device %q of user %q was added by a reset this verifier has not trusted", deviceID, userID),
				}
			}
			if d.ID == deviceID && !d.Active {
				return nil, deviceroster.Device{}, &VerificationError{
					Seq:    seq,
					Err:    ErrSignerDeviceRevoked,
					Detail: fmt.Sprintf("device %q of user %q is revoked", deviceID, userID),
				}
			}
		}
		return nil, deviceroster.Device{}, &VerificationError{
			Seq:    seq,
			Err:    ErrUnauthorizedSigner,
			Detail: fmt.Sprintf("device %q not found on roster of user %q", deviceID, userID),
		}
	}
	if !dev.CanSign() {
		return nil, deviceroster.Device{}, &VerificationError{
			Seq:    seq,
			Err:    ErrUnauthorizedSigner,
			Detail: fmt.Sprintf("device %q of user %q cannot sign organization roster entries", deviceID, userID),
		}
	}
	if !ed25519.Verify(dev.SigningPub, rec.Entry, rec.Signature) {
		return nil, deviceroster.Device{}, &VerificationError{
			Seq:    seq,
			Err:    ErrBadSignature,
			Detail: fmt.Sprintf("invalid signature by %q device %q", userID, deviceID),
		}
	}
	return userRoster, dev, nil
}

func readFramedFields(raw []byte) ([entryFieldCount][]byte, error) {
	var parts [entryFieldCount][]byte
	if !bytes.HasPrefix(raw, []byte(DomainEntry)) {
		return parts, fmt.Errorf("%w: wrong domain prefix", ErrInvalidEntry)
	}
	cursor := raw[len(DomainEntry):]
	for idx := range entryFieldCount {
		if len(cursor) < 4 {
			return parts, fmt.Errorf("%w: truncated length for field %d", ErrInvalidEntry, idx)
		}
		size := binary.BigEndian.Uint32(cursor[:4])
		cursor = cursor[4:]
		if uint64(size) > uint64(len(cursor)) {
			return parts, fmt.Errorf("%w: truncated payload for field %d", ErrInvalidEntry, idx)
		}
		parts[idx] = cursor[:size]
		cursor = cursor[size:]
	}
	if len(cursor) != 0 {
		return parts, fmt.Errorf("%w: %d trailing bytes", ErrInvalidEntry, len(cursor))
	}
	return parts, nil
}

func isKnownKind(kind EntryKind) bool {
	switch kind {
	case KindFound, KindAddMember, KindSetRole, KindRemoveMember, KindRefound:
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
	case KindFound:
		if e.Seq != 0 {
			return fmt.Errorf("%w: found must have seq 0", ErrInvalidEntry)
		}
		return validateMemberRoleAndRoot(e.Subject)
	case KindAddMember:
		if e.Seq == 0 {
			return fmt.Errorf("%w: add_member must have seq > 0", ErrInvalidEntry)
		}
		return validateMemberRoleAndRoot(e.Subject)
	case KindSetRole:
		if e.Seq == 0 {
			return fmt.Errorf("%w: set_role must have seq > 0", ErrInvalidEntry)
		}
		if !isValidRole(e.Subject.Role) {
			return fmt.Errorf("%w: invalid role %q", ErrInvalidEntry, e.Subject.Role)
		}
		if len(e.Subject.RosterRoot) != 0 {
			return fmt.Errorf("%w: set_role must leave roster_root empty", ErrInvalidEntry)
		}
		return nil
	case KindRefound:
		if e.Seq == 0 {
			return fmt.Errorf("%w: refound must have seq > 0", ErrInvalidEntry)
		}
		return validateMemberRoleAndRoot(e.Subject)
	case KindRemoveMember:
		if e.Seq == 0 {
			return fmt.Errorf("%w: remove_member must have seq > 0", ErrInvalidEntry)
		}
		if e.Subject.Role != "" || len(e.Subject.RosterRoot) != 0 {
			return fmt.Errorf("%w: remove_member must leave role and roster_root empty", ErrInvalidEntry)
		}
		return nil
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
	if e.OrganizationID == "" || !utf8.ValidString(e.OrganizationID) {
		return fmt.Errorf("%w: invalid organization_id", ErrInvalidEntry)
	}
	if e.Subject.UserID == "" || !utf8.ValidString(e.Subject.UserID) {
		return fmt.Errorf("%w: invalid subject user_id", ErrInvalidEntry)
	}
	if e.SignerUserID == "" || !utf8.ValidString(e.SignerUserID) {
		return fmt.Errorf("%w: invalid signer_user_id", ErrInvalidEntry)
	}
	if e.SignerDeviceID == "" || !utf8.ValidString(e.SignerDeviceID) {
		return fmt.Errorf("%w: invalid signer_device_id", ErrInvalidEntry)
	}
	if !utf8.ValidString(string(e.Kind)) {
		return fmt.Errorf("%w: invalid kind", ErrInvalidEntry)
	}
	if e.Seq == 0 && len(e.PrevHash) != 0 {
		return fmt.Errorf("%w: found prev_hash must be empty", ErrInvalidEntry)
	}
	if e.Seq > 0 && len(e.PrevHash) != sha256.Size {
		return fmt.Errorf("%w: prev_hash length %d, want %d", ErrInvalidEntry, len(e.PrevHash), sha256.Size)
	}
	return nil
}

func validateMemberRoleAndRoot(sub Subject) error {
	if !isValidRole(sub.Role) {
		return fmt.Errorf("%w: invalid role %q", ErrInvalidEntry, sub.Role)
	}
	if len(sub.RosterRoot) != sha256.Size {
		return fmt.Errorf("%w: roster_root length %d, want %d", ErrInvalidEntry, len(sub.RosterRoot), sha256.Size)
	}
	return nil
}

func isValidRole(r Role) bool {
	switch r {
	case RoleAdmin, RoleMember:
		return true
	default:
		return false
	}
}

func dupBytes(src []byte) []byte {
	if len(src) == 0 {
		return nil
	}
	dst := make([]byte, len(src))
	copy(dst, src)
	return dst
}
