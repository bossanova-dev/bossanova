package credsync

import (
	"bytes"
	"crypto/ed25519"
	"encoding/binary"
	"encoding/json"
	"errors"
)

// Signed envelopes authenticate the origin of an HPKE box. Base-mode HPKE alone
// would let an untrusted storage server inject its own known credential key.
type signedKeySeal struct {
	Version        int    `json:"version"`
	SignerDaemonID string `json:"signer_daemon_id"`
	Box            []byte `json:"box"`
	Signature      []byte `json:"signature"`
	// ExcludedIdentities are roster-revoked signing identities the signer left
	// out of this generation. Version 2 seals sign them together with the box,
	// so storage cannot strip them and leave a seal that still verifies. A
	// daemon that predates roster exclusions rejects version 2 on purpose: it
	// would reseal the generation to the revoked device it cannot see.
	ExcludedIdentities [][]byte `json:"excluded_identities,omitempty"`
}

const (
	keySealVersion          = 1
	keySealExclusionVersion = 2
)

// openedKeySeal is an authenticated credential key with the roster revocations
// its signer attested were excluded from the generation.
type openedKeySeal struct {
	key      []byte
	excluded map[string]bool
}

func keySealStatement(userID string, generation int64, recipientID string, recipientKey []byte, signerID string, box []byte) []byte {
	data := []byte("bossanova signed credential-key seal v1\x00")
	data = binary.BigEndian.AppendUint64(data, uint64(generation))
	for _, field := range [][]byte{[]byte(userID), []byte(recipientID), recipientKey, []byte(signerID), box} {
		data = binary.BigEndian.AppendUint32(data, uint32(len(field)))
		data = append(data, field...)
	}
	return data
}
func keySealExclusionStatement(sealStatement []byte, excluded [][]byte) []byte {
	data := append([]byte("bossanova credential-key revocation exclusion v1\x00"), sealStatement...)
	data = binary.BigEndian.AppendUint32(data, uint32(len(excluded)))
	for _, identity := range excluded {
		data = binary.BigEndian.AppendUint32(data, uint32(len(identity)))
		data = append(data, identity...)
	}
	return data
}

func (e *Engine) signKeySeal(recipient Device, generation int64, box []byte, excluded [][]byte) ([]byte, error) {
	if len(e.config.IdentityKey) != ed25519.PrivateKeySize {
		return nil, errors.New("credential sync: local signing identity unavailable")
	}
	pin, err := e.trust.PinnedIdentity(e.config.DaemonID)
	if err != nil || !bytes.Equal(pin, ed25519.PublicKey(e.config.IdentityKey[ed25519.SeedSize:])) {
		return nil, errors.New("credential sync: local signer does not match trusted identity")
	}
	seal := signedKeySeal{Version: keySealVersion, SignerDaemonID: e.config.DaemonID, Box: box}
	statement := keySealStatement(e.config.UserID, generation, recipient.DaemonID, recipient.DevicePublicKey, seal.SignerDaemonID, box)
	if len(excluded) > 0 {
		seal.Version = keySealExclusionVersion
		seal.ExcludedIdentities = excluded
		statement = keySealExclusionStatement(statement, excluded)
	}
	seal.Signature = ed25519.Sign(e.config.IdentityKey, statement)
	return json.Marshal(seal)
}

// openSignedKeySeal authenticates this daemon's seal and the roster revocations
// its signer excluded. A version 1 seal attests none, which fails closed: every
// known roster revocation then forces a fresh rotation.
func (e *Engine) openSignedKeySeal(generation int64, encoded []byte, devices []Device) (openedKeySeal, error) {
	highest, err := e.trust.HighestKeyGeneration()
	if err != nil {
		return openedKeySeal{}, err
	}
	if generation < highest {
		return openedKeySeal{}, ErrRollback
	}

	var seal signedKeySeal
	if len(encoded) > 1<<20 || json.Unmarshal(encoded, &seal) != nil ||
		(seal.Version != keySealVersion && seal.Version != keySealExclusionVersion) ||
		(seal.Version == keySealVersion && len(seal.ExcludedIdentities) > 0) {
		return openedKeySeal{}, errors.New("credential sync: invalid signed key seal")
	}
	pin, err := e.trust.PinnedIdentity(seal.SignerDaemonID)
	if err != nil {
		return openedKeySeal{}, errors.New("credential sync: key seal signer is not locally trusted")
	}
	signerVerified := false
	for _, d := range devices {
		if d.DaemonID != seal.SignerDaemonID || !bytes.Equal(d.IdentityPublicKey, pin) {
			continue
		}
		if d.Status == "enrolled" && e.previouslyAdmitted(d) {
			signerVerified = true
		}
		if d.Status == "revoked" && e.previouslyAdmitted(d) {
			previous, readErr := e.trust.AcceptedKeySeal(generation)
			signerVerified = readErr == nil && bytes.Equal(previous, encoded)
		}
	}
	statement := keySealStatement(e.config.UserID, generation, e.config.DaemonID, e.config.DeviceKey.PublicKey().Bytes(), seal.SignerDaemonID, seal.Box)
	if seal.Version == keySealExclusionVersion {
		statement = keySealExclusionStatement(statement, seal.ExcludedIdentities)
	}
	if !signerVerified || !ed25519.Verify(pin, statement, seal.Signature) {
		return openedKeySeal{}, errors.New("credential sync: invalid key seal origin")
	}
	key, err := OpenCredentialKey(e.config.DeviceKey, seal.Box, e.config.UserID, generation)
	if err != nil {
		return openedKeySeal{}, err
	}
	if err = e.rememberKeySeal(generation, encoded); err != nil {
		return openedKeySeal{}, err
	}
	opened := openedKeySeal{key: key, excluded: map[string]bool{}}
	for _, identity := range seal.ExcludedIdentities {
		opened.excluded[string(identity)] = true
	}
	return opened, nil
}
func (e *Engine) rememberKeySeal(generation int64, encoded []byte) error {
	return e.trust.SaveAcceptedKeySeal(generation, encoded)
}
func (e *Engine) rememberOwnSeal(generation int64, seals []KeySeal) error {
	for _, seal := range seals {
		if seal.DaemonID == e.config.DaemonID {
			return e.rememberKeySeal(generation, seal.SealedCredentialKey)
		}
	}
	return errors.New("credential sync: own key seal missing")
}
