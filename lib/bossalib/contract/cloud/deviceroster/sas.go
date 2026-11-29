package deviceroster

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"unicode/utf8"
)

// Commit computes the SHA-256 commitment for a 32-byte join nonce.
func Commit(nonceA []byte) ([32]byte, error) {
	if len(nonceA) != NonceSize {
		return [32]byte{}, fmt.Errorf("deviceroster: nonce length %d, want %d", len(nonceA), NonceSize)
	}
	h := sha256.New()
	h.Write([]byte(DomainJoinCommit))
	h.Write(nonceA)
	var out [32]byte
	h.Sum(out[:0])
	return out, nil
}

// VerifyCommit checks commit against nonceA in constant time.
func VerifyCommit(commit, nonceA []byte) bool {
	if len(commit) != sha256.Size || len(nonceA) != NonceSize {
		return false
	}
	want, err := Commit(nonceA)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(commit, want[:]) == 1
}

// SAS derives the zero-padded 6-digit short authentication string for a join handshake.
// requesterSealingPub is optional (nil or empty for signing-only devices) and must be
// SealingKeySize bytes when present.
func SAS(requestID string, approverSigningPub, requesterSigningPub, requesterSealingPub, nonceA, nonceB []byte) (string, error) {
	if requestID == "" || !utf8.ValidString(requestID) {
		return "", errors.New("deviceroster: sas requires a non-empty UTF-8 request_id")
	}
	if len(approverSigningPub) != ed25519.PublicKeySize {
		return "", fmt.Errorf("deviceroster: approver signing key length %d, want %d", len(approverSigningPub), ed25519.PublicKeySize)
	}
	if len(requesterSigningPub) != ed25519.PublicKeySize {
		return "", fmt.Errorf("deviceroster: requester signing key length %d, want %d", len(requesterSigningPub), ed25519.PublicKeySize)
	}
	if len(requesterSealingPub) != 0 && len(requesterSealingPub) != SealingKeySize {
		return "", fmt.Errorf("deviceroster: requester sealing key length %d, want 0 or %d", len(requesterSealingPub), SealingKeySize)
	}
	if len(nonceA) != NonceSize {
		return "", fmt.Errorf("deviceroster: nonceA length %d, want %d", len(nonceA), NonceSize)
	}
	if len(nonceB) != NonceSize {
		return "", fmt.Errorf("deviceroster: nonceB length %d, want %d", len(nonceB), NonceSize)
	}

	digest := sha256.Sum256(frame(
		DomainJoinSAS,
		[]byte(requestID),
		approverSigningPub,
		requesterSigningPub,
		requesterSealingPub,
		nonceA,
		nonceB,
	))
	code := binary.BigEndian.Uint32(digest[:4]) % 1_000_000
	return fmt.Sprintf("%06d", code), nil
}
