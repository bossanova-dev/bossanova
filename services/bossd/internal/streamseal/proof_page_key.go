package streamseal

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"strconv"
)

// ProofPageKeyContext binds a hosted proof page key to the daemon, the viewer
// device, the exact page head and the signed request that asked for it.
type ProofPageKeyContext struct {
	DaemonID       string
	ViewerDeviceID string
	SessionID      string
	PRNumber       int
	HeadSHA        string
	RequestNonce   []byte
}

func (pc ProofPageKeyContext) fields(data []byte) []byte {
	for _, field := range [][]byte{
		[]byte(pc.DaemonID), []byte(pc.ViewerDeviceID), []byte(pc.SessionID),
		[]byte(strconv.Itoa(pc.PRNumber)), []byte(pc.HeadSHA), pc.RequestNonce,
	} {
		data = appendField(data, field)
	}
	return data
}

func (pc ProofPageKeyContext) info() []byte {
	return pc.fields([]byte("bossanova proof page key v1\x00"))
}

func (pc ProofPageKeyContext) statement(viewerPub, box []byte) []byte {
	data := pc.fields([]byte("bossanova signed proof page key v1\x00"))
	return appendField(appendField(data, viewerPub), box)
}

func (pc ProofPageKeyContext) valid() bool {
	return pc.DaemonID != "" && pc.ViewerDeviceID != "" && pc.SessionID != "" &&
		pc.PRNumber > 0 && pc.HeadSHA != "" && len(pc.RequestNonce) == ViewerCommandNonceSize
}

// SealedProofPageKey carries the HPKE box (32-byte enc followed by ciphertext) and its signature.
type SealedProofPageKey struct{ Box, Signature []byte }

// SealProofPageKey seals a page key to one approved viewer and signs the box with the daemon identity.
func SealProofPageKey(viewerPub, key []byte, pc ProofPageKeyContext, identity ed25519.PrivateKey) (SealedProofPageKey, error) {
	box, signature, err := sealKey(viewerPub, key, pc, identity)
	return SealedProofPageKey{box, signature}, err
}

// OpenProofPageKey verifies the pinned daemon signature before opening the viewer's box.
func OpenProofPageKey(viewerPriv *ecdh.PrivateKey, daemonIdentity ed25519.PublicKey, pc ProofPageKeyContext, sealed SealedProofPageKey) ([]byte, error) {
	return openKey(viewerPriv, daemonIdentity, pc, sealed.Box, sealed.Signature)
}
