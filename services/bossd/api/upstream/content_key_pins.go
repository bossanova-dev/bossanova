package upstream

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/99designs/keyring"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	"github.com/recurser/bossd/internal/contentkeys"
)

type ContentKeyPins struct {
	Organizations map[string]orgroster.Head
	Users         map[string]core.Head
}
type ContentKeyPinStorage interface {
	Get(string) (ContentKeyPins, error)
	Set(string, ContentKeyPins) error
	// Enrolled reports whether this device ever had a verified owner, and so could have held a content key.
	Enrolled() (bool, error)
	MarkEnrolled() error
}
type ContentKeyPinStore struct {
	Ring      keyring.Keyring
	Namespace string
}

func OpenContentKeyPinStore(namespace string) (*ContentKeyPinStore, error) {
	ring, err := openKeyring()
	if err != nil {
		return nil, err
	}
	return &ContentKeyPinStore{Ring: ring, Namespace: namespace}, nil
}
func (s *ContentKeyPinStore) key(account string) string {
	sum := sha256.Sum256([]byte(s.Namespace + "\x00" + account))
	return "content-key-roster-pins:" + hex.EncodeToString(sum[:])
}
func (s *ContentKeyPinStore) Get(account string) (ContentKeyPins, error) {
	item, err := s.Ring.Get(s.key(account))
	if tokenKeyMissing(err) {
		return ContentKeyPins{}, nil
	}
	if err != nil {
		return ContentKeyPins{}, err
	}
	var pins ContentKeyPins
	err = json.Unmarshal(item.Data, &pins)
	return pins, err
}
func (s *ContentKeyPinStore) enrolledKey() string {
	sum := sha256.Sum256([]byte(s.Namespace + "\x00enrolled"))
	return "content-key-enrolled:" + hex.EncodeToString(sum[:])
}
func (s *ContentKeyPinStore) Enrolled() (bool, error) {
	_, err := s.Ring.Get(s.enrolledKey())
	if tokenKeyMissing(err) {
		return false, nil
	}
	return err == nil, err
}
func (s *ContentKeyPinStore) MarkEnrolled() error {
	return s.Ring.Set(keyring.Item{Key: s.enrolledKey(), Data: []byte("1"), Label: "Bossanova", Description: "Device content-key enrollment"})
}
func (s *ContentKeyPinStore) Set(account string, pins ContentKeyPins) error {
	data, err := json.Marshal(pins)
	if err != nil {
		return err
	}
	return s.Ring.Set(keyring.Item{Key: s.key(account), Data: data, Label: "Bossanova", Description: "Verified content-key roster heads"})
}
func (s *ContentKeyPinStore) heldKey(account string) string {
	sum := sha256.Sum256([]byte(s.Namespace + "\x00held\x00" + account))
	return "content-key-held:" + hex.EncodeToString(sum[:])
}

// HeldScopes returns the scopes this device has held a content key for under account.
func (s *ContentKeyPinStore) HeldScopes(account string) ([]contentkeys.Scope, error) {
	item, err := s.Ring.Get(s.heldKey(account))
	if tokenKeyMissing(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var scopes []contentkeys.Scope
	err = json.Unmarshal(item.Data, &scopes)
	return scopes, err
}

// MarkHeldScopes adds scopes to the account's held set; a held scope is never removed.
func (s *ContentKeyPinStore) MarkHeldScopes(account string, scopes []contentkeys.Scope) error {
	held, err := s.HeldScopes(account)
	if err != nil {
		return err
	}
	seen := make(map[contentkeys.Scope]bool, len(held))
	for _, scope := range held {
		seen[scope] = true
	}
	for _, scope := range scopes {
		if !seen[scope] {
			seen[scope] = true
			held = append(held, scope)
		}
	}
	data, err := json.Marshal(held)
	if err != nil {
		return err
	}
	return s.Ring.Set(keyring.Item{Key: s.heldKey(account), Data: data, Label: "Bossanova", Description: "Held content-key scopes"})
}
