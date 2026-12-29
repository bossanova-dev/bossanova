package deviceroster

import (
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"fmt"
	"unicode/utf8"
)

// NewDevicePolicy is the statement one of a person's devices signs to say
// whether their computers let in a device that only signed in to the account.
// The cloud stores and relays it but cannot write one. An account that never
// signed one lets new devices in.
type NewDevicePolicy struct {
	UserScope string
	// Revision starts at 1 and rises by one with each change, so an older
	// statement cannot replace a newer one.
	Revision uint64
	// LetsIn is whether signing in is enough.
	LetsIn bool
	// SetAt is in Unix seconds.
	SetAt          uint64
	SignerDeviceID string
}

// SignedNewDevicePolicy is a policy with its device's signature.
type SignedNewDevicePolicy struct {
	NewDevicePolicy
	Signature []byte
}

// EncodeNewDevicePolicy returns the domain-separated, length-framed bytes a
// device signs.
func EncodeNewDevicePolicy(p NewDevicePolicy) ([]byte, error) {
	if p.UserScope == "" || !utf8.ValidString(p.UserScope) {
		return nil, errors.New("deviceroster: new device policy requires non-empty UTF-8 user_scope")
	}
	if p.Revision == 0 {
		return nil, errors.New("deviceroster: new device policy revisions start at 1")
	}
	if p.SignerDeviceID == "" || !utf8.ValidString(p.SignerDeviceID) {
		return nil, errors.New("deviceroster: new device policy requires non-empty UTF-8 signer_device_id")
	}
	letsIn := byte(0)
	if p.LetsIn {
		letsIn = 1
	}
	return frame(
		DomainNewDevicePolicy,
		[]byte(p.UserScope),
		binary.BigEndian.AppendUint64(nil, p.Revision),
		[]byte{letsIn},
		binary.BigEndian.AppendUint64(nil, p.SetAt),
		[]byte(p.SignerDeviceID),
	), nil
}

// SignNewDevicePolicy signs p with the device key priv.
func SignNewDevicePolicy(p NewDevicePolicy, priv ed25519.PrivateKey) (SignedNewDevicePolicy, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return SignedNewDevicePolicy{}, fmt.Errorf("deviceroster: new device policy private key length %d, want %d", len(priv), ed25519.PrivateKeySize)
	}
	statement, err := EncodeNewDevicePolicy(p)
	if err != nil {
		return SignedNewDevicePolicy{}, err
	}
	return SignedNewDevicePolicy{NewDevicePolicy: p, Signature: ed25519.Sign(priv, statement)}, nil
}

// LetsNewDevicesIn reports whether signing in is enough for a new device to
// join r, given the newest policy, or nil when there is none.
//
// Turning it off holds even after the device that did so is removed. Turning
// it on holds only while that device is trusted. A policy that does not verify
// is an error and lets nothing in.
func (r *Roster) LetsNewDevicesIn(p *SignedNewDevicePolicy) (bool, error) {
	if p == nil {
		return true, nil
	}
	if p.UserScope != r.userScope {
		return false, fmt.Errorf("%w: new device policy for %q, want %q", ErrWrongUserScope, p.UserScope, r.userScope)
	}
	signer, ok := r.byID[p.SignerDeviceID]
	if !ok || signer.Pending || !signer.Kind.CanSign() || len(signer.SigningPub) != ed25519.PublicKeySize {
		return false, fmt.Errorf("%w: new device policy signer %q", ErrUnauthorizedSigner, p.SignerDeviceID)
	}
	statement, err := EncodeNewDevicePolicy(p.NewDevicePolicy)
	if err != nil {
		return false, err
	}
	if len(p.Signature) != ed25519.SignatureSize || !ed25519.Verify(signer.SigningPub, statement, p.Signature) {
		return false, fmt.Errorf("%w: new device policy", ErrBadSignature)
	}
	return p.LetsIn && signer.CanSign(), nil
}
