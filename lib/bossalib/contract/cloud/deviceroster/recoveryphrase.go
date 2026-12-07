package deviceroster

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"strings"
)

var recoveryEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// EncodeRecoveryPhrase encodes an Ed25519 seed as thirteen groups and a checksum.
func EncodeRecoveryPhrase(seed []byte) (string, error) {
	if len(seed) != ed25519.SeedSize {
		return "", errors.New("recovery seed must be 32 bytes")
	}
	encoded := recoveryEncoding.EncodeToString(seed)
	groups := make([]string, 0, 14)
	for i := 0; i < len(encoded); i += 4 {
		groups = append(groups, encoded[i:i+4])
	}
	sum := recoveryChecksum(seed)
	return strings.Join(append(groups, recoveryEncoding.EncodeToString(sum[:4])), " "), nil
}

// DecodeRecoveryPhrase rejects malformed phrases and checksum errors before use.
func DecodeRecoveryPhrase(phrase string) ([]byte, error) {
	groups := strings.Fields(strings.ToUpper(phrase))
	if len(groups) != 14 {
		return nil, errors.New("invalid recovery phrase")
	}
	encoded := strings.Join(groups[:13], "")
	seed, err := recoveryEncoding.DecodeString(encoded)
	if err != nil || len(seed) != ed25519.SeedSize {
		clear(seed)
		return nil, errors.New("invalid recovery phrase")
	}
	sum := recoveryChecksum(seed)
	checksum, err := recoveryEncoding.DecodeString(groups[13])
	if err != nil || !bytes.Equal(checksum, sum[:4]) || recoveryEncoding.EncodeToString(seed) != encoded || recoveryEncoding.EncodeToString(checksum) != groups[13] {
		clear(seed)
		return nil, errors.New("invalid recovery phrase checksum")
	}
	return seed, nil
}

func recoveryChecksum(seed []byte) [32]byte {
	h := sha256.New()
	_, _ = h.Write([]byte("bossanova-device-recovery-v1\x00"))
	_, _ = h.Write(seed)
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}
