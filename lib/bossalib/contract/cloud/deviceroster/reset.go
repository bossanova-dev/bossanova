package deviceroster

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"math"
	"time"
)

// ErrUntrustedReset reports a roster that a reset moved into a new epoch the
// caller's pinned head has not trusted. Callers that cannot ask a person to
// re-trust it, such as a teammate verifying a member's roster, fail closed.
var ErrUntrustedReset = errors.New("deviceroster: roster was reset and the reset is not trusted")

// Reset describes one reset entry on a verified roster.
type Reset struct {
	Seq         uint64
	Hash        [32]byte
	CreatedAt   uint64
	DeviceID    string
	DeviceKind  DeviceKind
	Fingerprint string
	// Pending reports that the verifier's pinned head is below this reset, so
	// the device it added is not trusted until a person re-trusts the reset.
	Pending bool
}

// Head returns the roster head at this reset entry. Re-trusting the reset
// means verifying again pinned at this head.
func (r Reset) Head() Head {
	return Head{Seq: r.Seq, Hash: r.Hash}
}

// CreatedTime returns the reset's signed creation time. Roster entries carry
// created_at in Unix seconds.
func (r Reset) CreatedTime() time.Time {
	if r.CreatedAt > math.MaxInt64 {
		return time.Unix(math.MaxInt64, 0).UTC()
	}
	return time.Unix(int64(r.CreatedAt), 0).UTC()
}

// Resets returns every reset entry on the roster in chain order.
func (r *Roster) Resets() []Reset {
	return append([]Reset(nil), r.resets...)
}

// PendingReset returns the latest reset the pinned head has not trusted, if
// any. Trusting it means verifying again pinned at its Head; every earlier
// reset is then trusted too.
func (r *Roster) PendingReset() (Reset, bool) {
	for i := len(r.resets) - 1; i >= 0; i-- {
		if r.resets[i].Pending {
			return r.resets[i], true
		}
	}
	return Reset{}, false
}

// RequireTrusted returns ErrUntrustedReset when the roster carries a reset
// its verifier's pinned head has not trusted.
func (r *Roster) RequireTrusted() error {
	if pending, ok := r.PendingReset(); ok {
		return fmt.Errorf("%w: reset at seq %d", ErrUntrustedReset, pending.Seq)
	}
	return nil
}

// TrustedHead returns the head a client may persist as its pin: the last
// entry before the first pending reset, or Head when nothing is pending. A
// client must never persist a head at or past a pending reset, or its next
// verification would trust the reset without a person deciding to.
func (r *Roster) TrustedHead() Head {
	return r.trustedHead
}

// EpochStart returns the seq of the latest trusted reset, or 0 when the
// roster was never reset. Devices added at or after it form the current epoch.
func (r *Roster) EpochStart() uint64 {
	var start uint64
	for _, reset := range r.resets {
		if !reset.Pending {
			start = reset.Seq
		}
	}
	return start
}

// ResetNotice is the one sentence every Go client shows for a pending reset.
// It names the date, the new device's kind and its fingerprint, and the
// command that trusts it once the user compared that fingerprint.
func ResetNotice(resetAt time.Time, deviceKind DeviceKind, fingerprint string) string {
	return fmt.Sprintf("This account's devices were reset on %s from a %s with fingerprint %s. If you did this, compare the fingerprint shown on that device, then run boss devices trust-reset --fingerprint %s",
		resetAt.UTC().Format("2006-01-02 15:04 MST"), DisplayText(string(deviceKind)), DisplayText(fingerprint), DisplayText(fingerprint))
}

// applyReset verifies a self-signed reset entry, revokes every device added
// before it, clears the recovery key and adds the new device. A reset past
// the pinned head marks it and everything after it pending.
func (s *verifyState) applyReset(entry Entry, rec Record, entryHash [32]byte) error {
	if !ed25519.Verify(entry.SigningPub, rec.Entry, rec.Signature) {
		return fmt.Errorf("%w: reset signature invalid at seq %d", ErrBadSignature, entry.Seq)
	}
	wantID, err := expectedSubjectID(entry)
	if err != nil {
		return err
	}
	if entry.DeviceID != wantID {
		return fmt.Errorf("%w: got %q, want %q", ErrDeviceIDMismatch, entry.DeviceID, wantID)
	}
	for _, id := range s.order {
		if dev := s.byID[id]; dev.Active || dev.Pending {
			s.revokeDevice(dev, entry.Seq)
		}
	}
	s.recoveryKey = nil
	s.untrustedRecoveryKey = nil
	if s.pinned != nil && entry.Seq > s.pinned.Seq {
		s.pending = true
	}
	fingerprint, err := Fingerprint(entry.SigningPub, entry.SealingPub)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidEntry, err)
	}
	s.resets = append(s.resets, Reset{
		Seq:         entry.Seq,
		Hash:        entryHash,
		CreatedAt:   entry.CreatedAt,
		DeviceID:    entry.DeviceID,
		DeviceKind:  entry.DeviceKind,
		Fingerprint: fingerprint,
		Pending:     s.pending,
	})
	return s.recordDevice(entry)
}
