package deviceroster

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	// JoinPayloadVersion is the current QR join payload format version.
	JoinPayloadVersion uint8 = 1

	joinPayloadFieldCount = 6
)

// JoinPayload is the QR payload carried by a requesting device during join approval.
type JoinPayload struct {
	Version    uint8
	RequestID  string
	DeviceKind DeviceKind
	SigningPub ed25519.PublicKey
	SealingPub []byte
	Label      string
}

// EncodeJoinPayload encodes p into an unpadded base64url QR string.
// A zero Version defaults to JoinPayloadVersion; any other non-current version is rejected.
func EncodeJoinPayload(p JoinPayload) (string, error) {
	if p.Version == 0 {
		p.Version = JoinPayloadVersion
	}
	if err := validateJoinPayload(p); err != nil {
		return "", err
	}
	raw := frame(
		DomainJoinPayload,
		[]byte{p.Version},
		[]byte(p.RequestID),
		[]byte(p.DeviceKind),
		p.SigningPub,
		p.SealingPub,
		[]byte(p.Label),
	)
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// DecodeJoinPayload strictly decodes an unpadded base64url QR join payload.
func DecodeJoinPayload(encoded string) (JoinPayload, error) {
	if encoded == "" || strings.ContainsAny(encoded, "\r\n=") {
		return JoinPayload{}, fmt.Errorf("%w: invalid base64url join payload", ErrInvalidEntry)
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return JoinPayload{}, fmt.Errorf("%w: decode base64url join payload: %w", ErrInvalidEntry, err)
	}
	fields, err := unframe(raw, DomainJoinPayload, joinPayloadFieldCount)
	if err != nil {
		return JoinPayload{}, err
	}
	if len(fields[0]) != 1 {
		return JoinPayload{}, fmt.Errorf("%w: join payload version length %d, want 1", ErrInvalidEntry, len(fields[0]))
	}
	p := JoinPayload{
		Version:    fields[0][0],
		RequestID:  string(fields[1]),
		DeviceKind: DeviceKind(fields[2]),
		SigningPub: ed25519.PublicKey(cloneBytes(fields[3])),
		SealingPub: cloneBytes(fields[4]),
		Label:      string(fields[5]),
	}
	if err := validateJoinPayload(p); err != nil {
		return JoinPayload{}, err
	}
	return p, nil
}

func validateJoinPayload(p JoinPayload) error {
	if p.Version != JoinPayloadVersion {
		return fmt.Errorf("%w: unsupported join payload version %d", ErrInvalidEntry, p.Version)
	}
	if p.RequestID == "" || !utf8.ValidString(p.RequestID) {
		return fmt.Errorf("%w: join payload requires non-empty UTF-8 request_id", ErrInvalidEntry)
	}
	if !isValidDeviceKind(p.DeviceKind) {
		return fmt.Errorf("%w: invalid join payload device_kind %q", ErrInvalidEntry, p.DeviceKind)
	}
	if len(p.SigningPub) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: join payload signing_pub length %d, want %d", ErrInvalidEntry, len(p.SigningPub), ed25519.PublicKeySize)
	}
	if len(p.SealingPub) != 0 && len(p.SealingPub) != SealingKeySize {
		return fmt.Errorf("%w: join payload sealing_pub length %d, want %d", ErrInvalidEntry, len(p.SealingPub), SealingKeySize)
	}
	if !utf8.ValidString(p.Label) {
		return fmt.Errorf("%w: join payload label is not valid UTF-8", ErrInvalidEntry)
	}
	return nil
}
