// Package streamseal authenticates sealed keys and encrypts terminal frames.
package streamseal

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hpke"
	"crypto/rand"
	"encoding/binary"
	"errors"
)

// AttachContext binds a key to both endpoints and one terminal attach.
type AttachContext struct {
	DaemonID       string
	ViewerDeviceID string
	AttachID       string
	ChatID         string
}

func (ac AttachContext) fields(data []byte) []byte {
	for _, field := range []string{ac.DaemonID, ac.ViewerDeviceID, ac.AttachID, ac.ChatID} {
		data = appendField(data, []byte(field))
	}
	return data
}
func appendField(data, field []byte) []byte {
	data = binary.BigEndian.AppendUint32(data, uint32(len(field)))
	return append(data, field...)
}
func (ac AttachContext) info() []byte {
	return ac.fields([]byte("bossanova terminal attach key v1\x00"))
}
func (ac AttachContext) statement(viewerPub, box []byte) []byte {
	data := ac.fields([]byte("bossanova signed terminal attach key v1\x00"))
	return appendField(appendField(data, viewerPub), box)
}
func (ac AttachContext) valid() bool {
	return ac.DaemonID != "" && ac.ViewerDeviceID != "" && ac.AttachID != "" && ac.ChatID != ""
}

// SealedAttachKey carries the HPKE box (32-byte enc followed by ciphertext) and its signature.
type SealedAttachKey struct{ Box, Signature []byte }

// NewAttachKey generates a fresh 32-byte key for one attach.
func NewAttachKey() ([]byte, error) {
	key := make([]byte, 32)
	_, err := rand.Read(key)
	return key, err
}

// SealAttachKey seals to the viewer and authenticates the box with the daemon identity.
func SealAttachKey(viewerPub, key []byte, ac AttachContext, identity ed25519.PrivateKey) (SealedAttachKey, error) {
	box, signature, err := sealKey(viewerPub, key, ac, identity)
	return SealedAttachKey{box, signature}, err
}

// OpenAttachKey verifies the pinned daemon signature before opening the viewer's box.
func OpenAttachKey(viewerPriv *ecdh.PrivateKey, daemonIdentity ed25519.PublicKey, ac AttachContext, sealed SealedAttachKey) ([]byte, error) {
	return openKey(viewerPriv, daemonIdentity, ac, sealed.Box, sealed.Signature)
}

// keyContext is the domain-separated binding of one sealed key: the HPKE info
// and the statement the daemon signs over the viewer key and the box.
type keyContext interface {
	info() []byte
	statement(viewerPub, box []byte) []byte
	valid() bool
}

func sealKey(viewerPub, key []byte, kc keyContext, identity ed25519.PrivateKey) (box, signature []byte, err error) {
	if len(key) != 32 || len(identity) != ed25519.PrivateKeySize || !kc.valid() {
		return nil, nil, errors.New("streamseal: invalid key context")
	}
	pub, err := ecdh.X25519().NewPublicKey(viewerPub)
	if err != nil {
		return nil, nil, err
	}
	hp, err := hpke.NewDHKEMPublicKey(pub)
	if err != nil {
		return nil, nil, err
	}
	box, err = hpke.Seal(hp, hpke.HKDFSHA256(), hpke.AES256GCM(), kc.info(), key)
	if err != nil {
		return nil, nil, err
	}
	return box, ed25519.Sign(identity, kc.statement(viewerPub, box)), nil
}

func openKey(viewerPriv *ecdh.PrivateKey, daemonIdentity ed25519.PublicKey, kc keyContext, box, signature []byte) ([]byte, error) {
	if viewerPriv == nil || viewerPriv.Curve() != ecdh.X25519() || len(daemonIdentity) != ed25519.PublicKeySize || !kc.valid() {
		return nil, errors.New("streamseal: invalid viewer context")
	}
	if !ed25519.Verify(daemonIdentity, kc.statement(viewerPriv.PublicKey().Bytes(), box), signature) {
		return nil, errors.New("streamseal: invalid daemon signature")
	}
	hp, err := hpke.NewDHKEMPrivateKey(viewerPriv)
	if err != nil {
		return nil, err
	}
	key, err := hpke.Open(hp, hpke.HKDFSHA256(), hpke.AES256GCM(), kc.info(), box)
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, errors.New("streamseal: invalid opened key")
	}
	return key, nil
}
