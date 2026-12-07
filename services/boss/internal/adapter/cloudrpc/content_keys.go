package cloudrpc

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"sync"

	"connectrpc.com/connect"
	"github.com/99designs/keyring"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// ContentKeyDevice holds an enrolled CLI device's identity and private sealing key.
type ContentKeyDevice struct {
	ID         string
	SealingKey *ecdh.PrivateKey
}

// LoadContentKeyDevice reads an existing enrolled identity from an open credential
// keyring. It never creates or enrolls a replacement for a missing identity.
func LoadContentKeyDevice(ring keyring.Keyring, key string) (ContentKeyDevice, error) {
	if ring == nil || key == "" {
		return ContentKeyDevice{}, errors.New("content keys: device keyring entry required")
	}
	item, err := ring.Get(key)
	if err != nil {
		return ContentKeyDevice{}, fmt.Errorf("content keys: read enrolled CLI identity: %w", err)
	}
	var stored struct {
		SigningKey []byte `json:"signing_key"`
		SealingKey []byte `json:"sealing_key"`
	}
	if err := json.Unmarshal(item.Data, &stored); err != nil {
		return ContentKeyDevice{}, errors.New("content keys: invalid CLI identity record")
	}
	if len(stored.SigningKey) != ed25519.PrivateKeySize || !bytes.Equal(ed25519.NewKeyFromSeed(stored.SigningKey[:ed25519.SeedSize]), stored.SigningKey) {
		return ContentKeyDevice{}, errors.New("content keys: invalid CLI signing key")
	}
	id, err := deviceroster.DeviceID(ed25519.PublicKey(stored.SigningKey[ed25519.SeedSize:]))
	if err != nil {
		return ContentKeyDevice{}, err
	}
	privateKey, err := ecdh.X25519().NewPrivateKey(stored.SealingKey)
	if err != nil {
		return ContentKeyDevice{}, errors.New("content keys: invalid CLI sealing key")
	}
	return ContentKeyDevice{ID: id, SealingKey: privateKey}, nil
}

// ContentKeyRosters contains projections already verified against the caller's
// pinned roots. Organization members' device rosters must match their signed roots.
type ContentKeyRosters struct {
	User          *deviceroster.Roster
	Organizations map[string]*orgroster.Roster
	Members       map[string]*deviceroster.Roster
}

func (r ContentKeyRosters) authorize(signer string, ref contentkey.KeyRef) (ed25519.PublicKey, error) {
	if ref.ScopeKind == contentkey.ScopeUser && r.User != nil && r.User.UserScope() == ref.ScopeID {
		if device, ok := r.User.Active(signer); ok {
			return device.SigningPub, nil
		}
	}
	if ref.ScopeKind == contentkey.ScopeOrganization {
		org := r.Organizations[ref.ScopeID]
		if org != nil && org.OrganizationID() == ref.ScopeID {
			for _, member := range org.Members() {
				roster := r.Members[member.UserID]
				if member.Role != orgroster.RoleAdmin || roster == nil || roster.UserScope() != member.UserID || roster.GenesisHash() != member.RosterRoot {
					continue
				}
				if device, ok := roster.Active(signer); ok {
					return device.SigningPub, nil
				}
			}
		}
	}
	return nil, errors.New("content keys: signer is not authorized by verified roster")
}

type remoteContentKey struct {
	key []byte
}

// RemoteContentKeys is an unwrap-only, memory-resident cache for a CLI device.
type RemoteContentKeys struct {
	client  *RemoteClient
	device  ContentKeyDevice
	mu      sync.RWMutex
	rosters ContentKeyRosters
	keys    map[contentkey.KeyRef]remoteContentKey
}

func (c *RemoteClient) NewContentKeys(device ContentKeyDevice, rosters ContentKeyRosters) (*RemoteContentKeys, error) {
	if c == nil || c.rpc == nil || device.ID == "" || device.SealingKey == nil || device.SealingKey.Curve() != ecdh.X25519() {
		return nil, errors.New("content keys: remote client and enrolled device required")
	}
	cache := &RemoteContentKeys{client: c, device: device}
	if err := cache.SetRosters(rosters); err != nil {
		return nil, err
	}
	var reader contentKeyReader = cache
	c.sealed.keys.Store(&reader)
	return cache, nil
}

// SetRosters replaces trust projections and removes keys outside current membership.
// The caller updates these after its pinned roster verifier accepts a change.
func (c *RemoteContentKeys) SetRosters(rosters ContentKeyRosters) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if rosters.User == nil {
		c.keys = nil
		c.rosters = ContentKeyRosters{}
		return errors.New("content keys: verified user roster required")
	}
	device, ok := rosters.User.Active(c.device.ID)
	if !ok || !bytes.Equal(device.SealingPub, c.device.SealingKey.PublicKey().Bytes()) {
		c.rosters = ContentKeyRosters{}
		c.keys = nil
		return errors.New("content keys: CLI sealing key is not on the active roster")
	}
	if c.rosters.User == nil || c.rosters.User.UserScope() != rosters.User.UserScope() || c.rosters.User.GenesisHash() != rosters.User.GenesisHash() {
		c.keys = nil
	}
	for ref := range c.keys {
		if !rosters.permits(ref) {
			delete(c.keys, ref)
		}
	}
	rosters.Organizations = maps.Clone(rosters.Organizations)
	rosters.Members = maps.Clone(rosters.Members)
	c.rosters = rosters
	return nil
}

func (r ContentKeyRosters) permits(ref contentkey.KeyRef) bool {
	if r.User == nil {
		return false
	}
	if ref.ScopeKind == contentkey.ScopeUser {
		return ref.ScopeID == r.User.UserScope()
	}
	org := r.Organizations[ref.ScopeID]
	if ref.ScopeKind != contentkey.ScopeOrganization || org == nil || org.OrganizationID() != ref.ScopeID {
		return false
	}
	_, root, active := org.Role(r.User.UserScope())
	return active && root == r.User.GenesisHash()
}

// Refresh verifies current keys while retaining historical keys already trusted
// under the same user identity and current organization membership.
func (c *RemoteContentKeys) Refresh(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	previous := c.keys
	c.keys = nil
	if c.rosters.User == nil {
		return errors.New("content keys: verified roster unavailable")
	}
	wraps, err := c.listWraps(ctx)
	if err != nil {
		return err
	}
	newest := make(map[contentkey.KeyRef]uint32)
	for _, w := range wraps {
		scope := w.Ref
		scope.Version = 0
		if w.Ref.Version > newest[scope] {
			newest[scope] = w.Ref.Version
		}
	}
	keys := make(map[contentkey.KeyRef]remoteContentKey)
	for ref, entry := range previous {
		if c.rosters.permits(ref) {
			keys[ref] = entry
		}
	}
	for _, wrap := range wraps {
		if !c.rosters.permits(wrap.Ref) {
			return errors.New("content keys: scope membership unavailable")
		}
		key, err := contentkey.Unwrap(wrap, c.device.ID, c.device.SealingKey, c.rosters.authorize)
		if err != nil {
			scope := wrap.Ref
			scope.Version = 0
			if wrap.Ref.Version < newest[scope] {
				continue
			}
			return fmt.Errorf("content keys: unwrap rejected: %w", err)
		}
		if old, ok := keys[wrap.Ref]; ok && !bytes.Equal(old.key, key) {
			return errors.New("content keys: conflicting key version")
		}
		keys[wrap.Ref] = remoteContentKey{key: key}
	}
	c.keys = keys
	return nil
}
func (c *RemoteContentKeys) listWraps(ctx context.Context) ([]contentkey.WrappedKey, error) {
	var wraps []contentkey.WrappedKey
	seen := make(map[string]bool)
	page := ""
	for {
		resp, err := c.client.rpc.ListContentKeyWraps(ctx, connect.NewRequest(&pb.ListContentKeyWrapsRequest{RecipientDeviceId: c.device.ID, PageToken: page}))
		if err != nil {
			return nil, err
		}
		for _, raw := range resp.Msg.Wraps {
			wrap, err := remoteWrappedKey(raw)
			if err != nil {
				return nil, err
			}
			if wrap.RecipientDeviceID != c.device.ID {
				return nil, errors.New("content keys: recipient mismatch")
			}
			wraps = append(wraps, wrap)
		}
		page = resp.Msg.NextPageToken
		if page == "" {
			return wraps, nil
		}
		if seen[page] {
			return nil, errors.New("content keys: repeated page token")
		}
		seen[page] = true
	}
}

func remoteWrappedKey(raw *pb.ContentKeyWrap) (contentkey.WrappedKey, error) {
	if raw == nil || raw.KeyRef == nil {
		return contentkey.WrappedKey{}, errors.New("content keys: missing key reference")
	}
	ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeKind(raw.KeyRef.ScopeKind), ScopeID: raw.KeyRef.ScopeId, Version: raw.KeyRef.KeyVersion}
	if !ref.Valid() || (raw.KeyRef.ScopeKind != pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER && raw.KeyRef.ScopeKind != pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION) {
		return contentkey.WrappedKey{}, errors.New("content keys: invalid key reference")
	}
	return contentkey.WrappedKey{Ref: ref, RecipientDeviceID: raw.RecipientDeviceId, SignerDeviceID: raw.SignerDeviceId, Box: raw.WrapBox, Signature: raw.Signature}, nil
}

func (c *RemoteContentKeys) Get(ref contentkey.KeyRef) ([]byte, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	entry, ok := c.keys[ref]
	if !ok {
		return nil, false
	}
	if !c.rosters.permits(ref) {
		return nil, false
	}
	return bytes.Clone(entry.key), true
}
