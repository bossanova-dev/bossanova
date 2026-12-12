package deviceroster

import (
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"fmt"
	"unicode/utf8"
)

// OwnerApproval is the statement an organization owner's trusted device signs
// to attest that it verified the SAS join handshake for another user's device.
// The requester's own daemon verifies this attestation against the signed
// organization roster before appending the new device to its own roster chain.
type OwnerApproval struct {
	OrganizationID   string
	RequesterUserID  string
	RequestID        string
	RequesterPayload []byte
	RequesterNonce   []byte
	ApproverNonce    []byte
	ApproverDeviceID string
}

// EncodeOwnerApprovalStatement returns the canonical domain-separated,
// length-framed bytes signed by an organization owner's approving device.
func EncodeOwnerApprovalStatement(a OwnerApproval) ([]byte, error) {
	if a.OrganizationID == "" || !utf8.ValidString(a.OrganizationID) {
		return nil, errors.New("deviceroster: owner approval requires non-empty UTF-8 organization_id")
	}
	if a.RequesterUserID == "" || !utf8.ValidString(a.RequesterUserID) {
		return nil, errors.New("deviceroster: owner approval requires non-empty UTF-8 requester_user_id")
	}
	if a.RequestID == "" || !utf8.ValidString(a.RequestID) {
		return nil, errors.New("deviceroster: owner approval requires non-empty UTF-8 request_id")
	}
	if len(a.RequesterPayload) == 0 {
		return nil, errors.New("deviceroster: owner approval requires non-empty requester_payload")
	}
	if len(a.RequesterNonce) != NonceSize {
		return nil, fmt.Errorf("deviceroster: owner approval requester_nonce length %d, want %d", len(a.RequesterNonce), NonceSize)
	}
	if len(a.ApproverNonce) != NonceSize {
		return nil, fmt.Errorf("deviceroster: owner approval approver_nonce length %d, want %d", len(a.ApproverNonce), NonceSize)
	}
	if a.ApproverDeviceID == "" || !utf8.ValidString(a.ApproverDeviceID) {
		return nil, errors.New("deviceroster: owner approval requires non-empty UTF-8 approver_device_id")
	}

	payloadHash := sha256.Sum256(a.RequesterPayload)
	return frame(
		DomainOwnerApproval,
		[]byte(a.OrganizationID),
		[]byte(a.RequesterUserID),
		[]byte(a.RequestID),
		payloadHash[:],
		a.RequesterNonce,
		a.ApproverNonce,
		[]byte(a.ApproverDeviceID),
	), nil
}

// SignOwnerApproval signs a canonical owner-approval statement with priv.
func SignOwnerApproval(a OwnerApproval, priv ed25519.PrivateKey) ([]byte, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("deviceroster: owner approval private key length %d, want %d", len(priv), ed25519.PrivateKeySize)
	}
	stmt, err := EncodeOwnerApprovalStatement(a)
	if err != nil {
		return nil, err
	}
	return ed25519.Sign(priv, stmt), nil
}

// VerifyOwnerApproval checks that sig is a valid Ed25519 signature by pub over
// the canonical owner-approval statement for a.
func VerifyOwnerApproval(a OwnerApproval, sig []byte, pub ed25519.PublicKey) error {
	if len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: public key length %d, want %d", ErrBadSignature, len(pub), ed25519.PublicKeySize)
	}
	if len(sig) != ed25519.SignatureSize {
		return fmt.Errorf("%w: signature length %d, want %d", ErrBadSignature, len(sig), ed25519.SignatureSize)
	}
	stmt, err := EncodeOwnerApprovalStatement(a)
	if err != nil {
		return err
	}
	if !ed25519.Verify(pub, stmt, sig) {
		return fmt.Errorf("%w: owner approval signature verification failed", ErrBadSignature)
	}
	return nil
}
