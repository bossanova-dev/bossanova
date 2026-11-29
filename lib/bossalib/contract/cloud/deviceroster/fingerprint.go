package deviceroster

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"fmt"
	"strings"
)

// Fingerprint computes the unified XXXX-XXXX-XXXX-XXXX device fingerprint over
// an optional Ed25519 signing key and an optional X25519 sealing key. At least
// one key must be present, and any non-empty key must be 32 bytes.
func Fingerprint(signingPub, sealingPub []byte) (string, error) {
	if len(signingPub) == 0 && len(sealingPub) == 0 {
		return "", errors.New("deviceroster: fingerprint requires at least one public key")
	}
	if len(signingPub) != 0 && len(signingPub) != ed25519.PublicKeySize {
		return "", fmt.Errorf("deviceroster: signing public key length %d, want %d", len(signingPub), ed25519.PublicKeySize)
	}
	if len(sealingPub) != 0 && len(sealingPub) != SealingKeySize {
		return "", fmt.Errorf("deviceroster: sealing public key length %d, want %d", len(sealingPub), SealingKeySize)
	}
	digest := sha256.Sum256(frame(DomainFingerprint, signingPub, sealingPub))
	encoded := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(digest[:10])
	return strings.Join([]string{encoded[:4], encoded[4:8], encoded[8:12], encoded[12:16]}, "-"), nil
}
