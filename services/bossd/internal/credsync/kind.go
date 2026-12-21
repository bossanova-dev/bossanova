package credsync

import (
	"errors"

	"github.com/recurser/bossalib/agentcred"
)

// ErrCredentialKindMismatch means a blob's authenticated kind and its plaintext
// disagree: a profile under the plain context, or a plain credential under the
// profile one. Nothing that reads it installs it.
var ErrCredentialKindMismatch = errors.New("credential sync: credential kind does not match its contents")

// ErrProfileNotConverged refuses to merge an independently added third-party
// account into a published one. A profile has no login to compare, and whichever
// copy lost would change another daemon's pool.
var ErrProfileNotConverged = errors.New("credential sync: a third-party upstream account cannot merge with a published one; remove it on this daemon and let sync install the published copy")

// kindOf classifies plaintext the daemon is about to distribute.
func kindOf(plain []byte) CredentialKind {
	if agentcred.DeclaresUpstreamProfile(plain) {
		return CredentialKindUpstreamProfile
	}
	return ""
}

func (e *Engine) aadFor(blob Blob, kind CredentialKind) CredentialAAD {
	aad := e.aad(blob)
	aad.Kind = kind
	return aad
}

// seal encrypts plain under key with the context its kind requires, so a profile
// can only ever be opened by a daemon that knows the profile kind.
func (e *Engine) seal(key, plain []byte, blob Blob) ([]byte, error) {
	return EncryptCredential(key, plain, e.aadFor(blob, kindOf(plain)))
}

// open decrypts a blob under the plain context, then the profile one, and
// requires the plaintext to be the kind it was authenticated as.
func (e *Engine) open(blob Blob) ([]byte, error) {
	var firstErr error
	for _, kind := range []CredentialKind{"", CredentialKindUpstreamProfile} {
		plain, err := DecryptCredential(e.key, blob.Ciphertext, e.aadFor(blob, kind))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if kindOf(plain) != kind {
			return nil, ErrCredentialKindMismatch
		}
		return plain, nil
	}
	return nil, firstErr
}
