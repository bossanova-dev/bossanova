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
		if device, ok := r.User.Active(signer); ok && device.CanSign() {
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
				if device, ok := roster.Active(signer); ok && device.CanSign() {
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
	client        *RemoteClient
	device        ContentKeyDevice
	mu            sync.RWMutex
	rosters       ContentKeyRosters
	keys          map[contentkey.KeyRef]remoteContentKey
	heldScopes    map[contentkey.KeyRef]bool
	personalOrgs  map[string]bool
	personalOrgID string
}

func (c *RemoteClient) NewContentKeys(device ContentKeyDevice, rosters ContentKeyRosters) (*RemoteContentKeys, error) {
	if c == nil || c.rpc == nil || device.ID == "" || device.SealingKey == nil || device.SealingKey.Curve() != ecdh.X25519() {
		return nil, errors.New("content keys: remote client and enrolled device required")
	}
	cache := &RemoteContentKeys{client: c, device: device}
	if err := cache.SetRosters(rosters); err != nil {
		return nil, err
	}
	c.useSealedKeys(cache)
	return cache, nil
}

// SetRosters replaces trust projections and removes keys outside current membership.
// The caller updates these after its pinned roster verifier accepts a change.
func (c *RemoteContentKeys) SetRosters(rosters ContentKeyRosters) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if rosters.User == nil {
		c.keys = nil
		c.heldScopes = nil
		c.personalOrgs = nil
		c.personalOrgID = ""
		c.rosters = ContentKeyRosters{}
		return errors.New("content keys: verified user roster required")
	}
	device, ok := rosters.User.Active(c.device.ID)
	if !ok || !bytes.Equal(device.SealingPub, c.device.SealingKey.PublicKey().Bytes()) {
		c.rosters = ContentKeyRosters{}
		c.keys = nil
		c.heldScopes = nil
		c.personalOrgs = nil
		c.personalOrgID = ""
		return errors.New("content keys: CLI sealing key is not on the active roster")
	}
	if c.rosters.User == nil || c.rosters.User.UserScope() != rosters.User.UserScope() || c.rosters.User.GenesisHash() != rosters.User.GenesisHash() {
		c.keys = nil
		c.heldScopes = nil
		c.personalOrgs = nil
		c.personalOrgID = ""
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
	if c.heldScopes == nil {
		c.heldScopes = make(map[contentkey.KeyRef]bool)
	}
	for ref := range keys {
		c.heldScopes[contentkey.KeyRef{ScopeKind: ref.ScopeKind, ScopeID: ref.ScopeID}] = true
	}
	c.personalOrgs = nil
	return nil
}

func (c *RemoteContentKeys) listWraps(ctx context.Context) ([]contentkey.WrappedKey, error) {
	return c.listWrapsFor(ctx, c.device.ID, nil)
}

func (c *RemoteContentKeys) listWrapsFor(ctx context.Context, recipientDeviceID string, scope *contentkey.KeyRef) ([]contentkey.WrappedKey, error) {
	var wraps []contentkey.WrappedKey
	seen := make(map[string]bool)
	page := ""
	for {
		req := &pb.ListContentKeyWrapsRequest{RecipientDeviceId: recipientDeviceID, PageToken: page}
		if scope != nil {
			req.ScopeKind = pb.ContentKeyScope(scope.ScopeKind)
			req.ScopeId = scope.ScopeID
		}
		resp, err := c.client.rpc.ListContentKeyWraps(ctx, connect.NewRequest(req))
		if err != nil {
			return nil, err
		}
		for _, raw := range resp.Msg.Wraps {
			wrap, err := remoteWrappedKey(raw)
			if err != nil {
				return nil, err
			}
			if wrap.RecipientDeviceID != recipientDeviceID {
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

type orgKind int

const (
	orgKindUnknown orgKind = iota
	orgKindPersonal
	orgKindTeam
)

func (c *RemoteContentKeys) hasScopeKeyLocked(kind contentkey.ScopeKind, scopeID string) bool {
	for ref := range c.keys {
		if ref.ScopeKind == kind && ref.ScopeID == scopeID && c.rosters.permits(ref) {
			return true
		}
	}
	return false
}

func (c *RemoteContentKeys) hasHeldScopeLocked(kind contentkey.ScopeKind, scopeID string) bool {
	if c.heldScopes[contentkey.KeyRef{ScopeKind: kind, ScopeID: scopeID}] {
		return true
	}
	return c.hasScopeKeyLocked(kind, scopeID)
}

func (c *RemoteContentKeys) hasUserKeyWithoutTeamRoster(organizationID string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.rosters.User == nil || c.rosters.Organizations[organizationID] != nil {
		return false
	}
	return c.hasHeldScopeLocked(contentkey.ScopeUser, c.rosters.User.UserScope())
}

func (c *RemoteContentKeys) UserSealingKey(ctx context.Context) (sealingKeyResult, error) {
	return c.personalSealingKey(ctx)
}

func (c *RemoteContentKeys) SealingKey(ctx context.Context, organizationID string) (sealingKeyResult, error) {
	c.mu.RLock()
	hasUser := c.rosters.User != nil
	c.mu.RUnlock()
	if !hasUser {
		return sealingKeyResult{status: sealingKeyRotationPending}, nil
	}
	kind, err := c.classifyOrg(ctx, organizationID)
	if err != nil {
		return sealingKeyResult{status: sealingKeyRotationPending}, err
	}
	switch kind {
	case orgKindPersonal:
		return c.personalSealingKey(ctx)
	case orgKindTeam:
		return c.teamSealingKey(ctx, organizationID)
	default:
		return sealingKeyResult{status: sealingKeyRotationPending}, nil
	}
}

func (c *RemoteContentKeys) classifyOrg(ctx context.Context, organizationID string) (orgKind, error) {
	c.mu.RLock()
	if c.rosters.Organizations[organizationID] != nil || c.hasHeldScopeLocked(contentkey.ScopeOrganization, organizationID) {
		c.mu.RUnlock()
		return orgKindTeam, nil
	}
	if c.personalOrgID != "" && c.personalOrgID == organizationID {
		c.mu.RUnlock()
		return orgKindPersonal, nil
	}
	if personal, ok := c.personalOrgs[organizationID]; ok {
		c.mu.RUnlock()
		if personal {
			return orgKindPersonal, nil
		}
		return orgKindTeam, nil
	}
	c.mu.RUnlock()

	resp, err := c.client.rpc.ListOrganizations(ctx, connect.NewRequest(&pb.ListOrganizationsRequest{}))
	if err != nil {
		return orgKindUnknown, err
	}
	c.mu.Lock()
	if c.personalOrgs == nil {
		c.personalOrgs = make(map[string]bool, len(resp.Msg.GetOrganizations()))
	}
	for _, org := range resp.Msg.GetOrganizations() {
		c.personalOrgs[org.GetId()] = org.GetIsPersonal()
		if org.GetIsPersonal() && c.personalOrgID == "" {
			c.personalOrgID = org.GetId()
		}
	}
	personal, ok := c.personalOrgs[organizationID]
	c.mu.Unlock()
	if !ok {
		return orgKindUnknown, nil
	}
	if personal {
		return orgKindPersonal, nil
	}
	return orgKindTeam, nil
}

func (c *RemoteContentKeys) latestForScope(kind contentkey.ScopeKind, scopeID string) (contentkey.KeyRef, []byte, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	var bestRef contentkey.KeyRef
	var bestKey []byte
	for ref, entry := range c.keys {
		if ref.ScopeKind != kind || ref.ScopeID != scopeID || !c.rosters.permits(ref) {
			continue
		}
		if ref.Version > bestRef.Version {
			bestRef = ref
			bestKey = entry.key
		}
	}
	if bestRef.Version == 0 {
		return contentkey.KeyRef{}, nil, false
	}
	return bestRef, bytes.Clone(bestKey), true
}

func (c *RemoteContentKeys) personalSealingKey(ctx context.Context) (sealingKeyResult, error) {
	c.mu.RLock()
	user := c.rosters.User
	c.mu.RUnlock()
	if user == nil {
		return sealingKeyResult{status: sealingKeyRotationPending}, nil
	}
	ref, key, ok := c.latestForScope(contentkey.ScopeUser, user.UserScope())
	if !ok {
		c.mu.RLock()
		held := c.hasHeldScopeLocked(contentkey.ScopeUser, user.UserScope())
		c.mu.RUnlock()
		if held {
			return sealingKeyResult{status: sealingKeyRotationPending}, nil
		}
		return sealingKeyResult{status: sealingKeyLegacy}, nil
	}
	var revoked []string
	for _, d := range user.Devices() {
		if !d.Active {
			revoked = append(revoked, d.ID)
		}
	}
	if len(revoked) > 0 {
		held, err := c.anyRevokedHoldsVersion(ctx, contentkey.KeyRef{ScopeKind: contentkey.ScopeUser, ScopeID: user.UserScope()}, revoked, ref.Version)
		if err != nil || held {
			clear(key)
			return sealingKeyResult{status: sealingKeyRotationPending}, nil
		}
	}
	return sealingKeyResult{status: sealingKeyReady, key: key, ref: ref}, nil
}

func (c *RemoteContentKeys) teamSealingKey(ctx context.Context, organizationID string) (sealingKeyResult, error) {
	resp, err := c.client.rpc.GetContentKeyRotationState(ctx, connect.NewRequest(&pb.GetContentKeyRotationStateRequest{OrganizationId: organizationID}))
	if err != nil {
		return sealingKeyResult{}, err
	}
	latestVersion := resp.Msg.GetLatestKeyVersion()
	rotationDue := resp.Msg.GetIsRotationDue()
	ref, key, ok := c.latestForScope(contentkey.ScopeOrganization, organizationID)
	if latestVersion == 0 && !rotationDue {
		if ok {
			clear(key)
			return sealingKeyResult{status: sealingKeyRotationPending}, nil
		}
		c.mu.RLock()
		heldTeam := c.hasHeldScopeLocked(contentkey.ScopeOrganization, organizationID)
		c.mu.RUnlock()
		if heldTeam || c.hasUserKeyWithoutTeamRoster(organizationID) {
			return sealingKeyResult{status: sealingKeyRotationPending}, nil
		}
		return sealingKeyResult{status: sealingKeyLegacy}, nil
	}
	if rotationDue {
		clear(key)
		return sealingKeyResult{status: sealingKeyRotationPending}, nil
	}
	if !ok || ref.Version < latestVersion {
		clear(key)
		if err := c.Refresh(ctx); err != nil {
			return sealingKeyResult{status: sealingKeyRotationPending}, nil
		}
		ref, key, ok = c.latestForScope(contentkey.ScopeOrganization, organizationID)
	}
	if !ok || ref.Version != latestVersion {
		clear(key)
		return sealingKeyResult{status: sealingKeyRotationPending}, nil
	}
	revoked, valid := c.revokedOrgDevices(organizationID)
	if !valid {
		clear(key)
		return sealingKeyResult{status: sealingKeyRotationPending}, nil
	}
	if len(revoked) > 0 {
		held, err := c.anyRevokedHoldsVersion(ctx, contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: organizationID}, revoked, ref.Version)
		if err != nil || held {
			clear(key)
			return sealingKeyResult{status: sealingKeyRotationPending}, nil
		}
	}
	return sealingKeyResult{status: sealingKeyReady, key: key, ref: ref}, nil
}

type hostedDeviceKey struct {
	signingPub []byte
	sealingPub []byte
}

func (k hostedDeviceKey) equal(other hostedDeviceKey) bool {
	return len(k.signingPub) > 0 && len(k.sealingPub) > 0 &&
		bytes.Equal(k.signingPub, other.signingPub) &&
		bytes.Equal(k.sealingPub, other.sealingPub)
}

type activeHostedDevice struct {
	key      hostedDeviceKey
	conflict bool
}

func (c *RemoteContentKeys) revokedOrgDevices(organizationID string) ([]string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	org := c.rosters.Organizations[organizationID]
	if org == nil || org.OrganizationID() != organizationID {
		return nil, false
	}
	activeMembers := make(map[string]struct{}, len(org.Members()))
	activeHosted := make(map[string]activeHostedDevice)
	revokedHosted := make(map[string][]hostedDeviceKey)
	revokedOther := make(map[string]struct{})
	for _, member := range org.Members() {
		activeMembers[member.UserID] = struct{}{}
		roster := c.rosters.Members[member.UserID]
		if roster == nil || roster.UserScope() != member.UserID || roster.GenesisHash() != member.RosterRoot {
			return nil, false
		}
		recordOrgMemberDevices(roster.Devices(), true, activeHosted, revokedHosted, revokedOther)
	}
	for userID, roster := range c.rosters.Members {
		if _, active := activeMembers[userID]; active || roster == nil {
			continue
		}
		recordOrgMemberDevices(roster.Devices(), false, activeHosted, revokedHosted, revokedOther)
	}
	return finalizeRevokedOrgDevices(activeHosted, revokedHosted, revokedOther), true
}

func recordOrgMemberDevices(
	devices []deviceroster.Device,
	memberActive bool,
	activeHosted map[string]activeHostedDevice,
	revokedHosted map[string][]hostedDeviceKey,
	revokedOther map[string]struct{},
) {
	for _, d := range devices {
		isHosted := d.Kind == deviceroster.DeviceKindHostedService
		key := hostedDeviceKey{signingPub: d.SigningPub, sealingPub: d.SealingPub}
		if memberActive && d.Active {
			if isHosted {
				recordActiveHostedDevice(activeHosted, d.ID, key)
			}
			continue
		}
		if isHosted {
			revokedHosted[d.ID] = append(revokedHosted[d.ID], key)
		} else {
			revokedOther[d.ID] = struct{}{}
		}
	}
}

func recordActiveHostedDevice(activeHosted map[string]activeHostedDevice, id string, key hostedDeviceKey) {
	if prev, ok := activeHosted[id]; !ok {
		activeHosted[id] = activeHostedDevice{key: key}
	} else if prev.conflict || !prev.key.equal(key) {
		activeHosted[id] = activeHostedDevice{conflict: true}
	}
}

func finalizeRevokedOrgDevices(
	activeHosted map[string]activeHostedDevice,
	revokedHosted map[string][]hostedDeviceKey,
	revokedOther map[string]struct{},
) []string {
	revoked := make([]string, 0, len(revokedOther)+len(revokedHosted))
	for id := range revokedOther {
		revoked = append(revoked, id)
	}
	for id, revokedKeys := range revokedHosted {
		if _, dup := revokedOther[id]; dup {
			continue
		}
		if !hostedStillActiveWithSameKey(activeHosted, id, revokedKeys) {
			revoked = append(revoked, id)
		}
	}
	return revoked
}

func hostedStillActiveWithSameKey(activeHosted map[string]activeHostedDevice, id string, revokedKeys []hostedDeviceKey) bool {
	active, ok := activeHosted[id]
	if !ok || active.conflict {
		return false
	}
	for _, rk := range revokedKeys {
		if !active.key.equal(rk) {
			return false
		}
	}
	return true
}

func (c *RemoteContentKeys) anyRevokedHoldsVersion(ctx context.Context, scope contentkey.KeyRef, revoked []string, version uint32) (bool, error) {
	for _, deviceID := range revoked {
		wraps, err := c.listWrapsFor(ctx, deviceID, &scope)
		if err != nil {
			return false, err
		}
		for _, w := range wraps {
			if w.Ref.Version == version {
				return true, nil
			}
		}
	}
	return false, nil
}
