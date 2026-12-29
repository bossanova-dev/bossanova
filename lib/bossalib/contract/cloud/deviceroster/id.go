package deviceroster

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base32"
	"fmt"
	"strings"
)

const (
	// DomainDeviceID separates standard Ed25519 signing-key device ID hashes.
	DomainDeviceID = "bossanova device id v1\x00"
	// DomainLegacyDeviceID separates legacy sealing-only browser device ID hashes.
	DomainLegacyDeviceID = "bossanova legacy device id v1\x00"
	// DomainFingerprint separates unified device fingerprint hashes.
	DomainFingerprint = "bossanova device v1\x00"
	// DomainEntry separates canonical roster entry encodings.
	DomainEntry = "bossanova device roster v1\x00"
	// DomainJoinCommit separates join SAS commitment hashes.
	DomainJoinCommit = "bossanova device join commit v1\x00"
	// DomainJoinSAS separates 6-digit join SAS derivations.
	DomainJoinSAS = "bossanova device join sas v1\x00"
	// DomainJoinPayload separates QR join payload encodings.
	DomainJoinPayload = "bossanova device join payload v1\x00"
	// DomainOwnerApproval separates organization-owner join approval attestations.
	DomainOwnerApproval = "bossanova device join owner approval v1\x00"
	// DomainNewDevicePolicy separates statements on letting new devices in.
	DomainNewDevicePolicy = "bossanova new device policy v1\x00"

	// SealingKeySize is the byte length of an X25519 sealing public key.
	SealingKeySize = 32
	// NonceSize is the byte length of a SAS join nonce.
	NonceSize = 32
)

// DeviceID derives the canonical device identifier from an Ed25519 signing public key.
func DeviceID(signingPub ed25519.PublicKey) (string, error) {
	if len(signingPub) != ed25519.PublicKeySize {
		return "", fmt.Errorf("deviceroster: signing public key length %d, want %d", len(signingPub), ed25519.PublicKeySize)
	}
	return formatDeviceID(DomainDeviceID, signingPub), nil
}

// LegacyDeviceID derives the device identifier for a legacy sealing-only browser
// from its X25519 sealing public key.
func LegacyDeviceID(sealingPub []byte) (string, error) {
	if len(sealingPub) != SealingKeySize {
		return "", fmt.Errorf("deviceroster: sealing public key length %d, want %d", len(sealingPub), SealingKeySize)
	}
	return formatDeviceID(DomainLegacyDeviceID, sealingPub), nil
}

func formatDeviceID(domain string, key []byte) string {
	h := sha256.New()
	h.Write([]byte(domain))
	h.Write(key)
	sum := h.Sum(nil)
	return "dev_" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:16]))
}

func cloneBytes(src []byte) []byte {
	if len(src) == 0 {
		return nil
	}
	dst := make([]byte, len(src))
	copy(dst, src)
	return dst
}
