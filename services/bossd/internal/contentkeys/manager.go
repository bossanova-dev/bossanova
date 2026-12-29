package contentkeys

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	"github.com/rs/zerolog"
)

const RotationPollInterval = 5 * time.Minute

// syncTimeout bounds one Sync; a decision stays fresh for one poll plus one sync.
const syncTimeout = 30 * time.Second

var ErrAlreadyExists = errors.New("content key wrap already exists")

// ErrUnowned means no registered owner exists for this device, so it cannot hold a content key.
var ErrUnowned = errors.New("content key owner unavailable")

type Scope struct {
	Kind contentkey.ScopeKind
	ID   string
}
type Device struct {
	ID         string
	SigningKey ed25519.PublicKey
	SealingKey []byte
	CanWrap    bool
}
type Identity struct {
	DeviceID, Account string
	SigningKey        ed25519.PrivateKey
	SealingKey        *ecdh.PrivateKey
}
type ScopeRoster struct {
	Scope          Scope
	Devices        []Device
	Revoked        []string
	CanMint        bool
	VerifiedRoster bool
	// Err means this scope's roster could not be verified. Its keys are not
	// synced this round and it seals nothing until a later sync verifies it;
	// every other scope syncs on its own.
	Err error
}

// RoutingError is a failure to list the organizations (OrganizationID "") or
// one organization's repositories, which decide the scope a session seals under.
type RoutingError struct {
	OrganizationID string
	Err            error
}

type Snapshot struct {
	Identity Identity
	Scopes   []ScopeRoster
	Sessions SessionScopes
	Routing  []RoutingError
}
type Rotation struct {
	Latest uint32
	Due    bool
}
type Roster interface {
	Snapshot(context.Context) (Snapshot, error)
}
type Remote interface {
	List(context.Context, Scope, string) ([]contentkey.WrappedKey, error)
	Publish(context.Context, []contentkey.WrappedKey) error
	Rotation(context.Context, string) (Rotation, error)
}

// HeldStore keeps, per account, the scopes this device has held a key for, so a
// restart never reads a once-keyed scope as legacy on bosso's word.
type HeldStore interface {
	HeldScopes(account string) ([]Scope, error)
	MarkHeldScopes(account string, scopes []Scope) error
}
type Config struct {
	Roster          Roster
	Remote          Remote
	Held            HeldStore
	Now             func() time.Time
	OnKeysAvailable func()
	// Logger receives each distinct sync problem once; the zero value discards.
	Logger zerolog.Logger
}
type scopeKeys struct {
	keys           map[uint32][]byte
	latest         uint32
	ready          bool
	legacy         bool
	verifiedRoster bool
}
type Manager struct {
	cfg           Config
	syncMu        sync.Mutex
	mu            sync.RWMutex
	account       string
	scopes        map[Scope]scopeKeys
	held          map[Scope]bool
	verifiedOrgs  map[string]bool
	personalOrgID string
	unowned       bool
	reopened      uint64
	sessions      SessionScopes
	epoch         uint64
	checked       time.Time
	refresh       chan struct{}
	statusMu      sync.Mutex
	status        Status
}

func New(cfg Config) *Manager {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Manager{cfg: cfg, scopes: make(map[Scope]scopeKeys), held: make(map[Scope]bool), verifiedOrgs: make(map[string]bool), refresh: make(chan struct{}, 1)}
}
func (m *Manager) RequestSync() {
	select {
	case m.refresh <- struct{}{}:
	default:
	}
}
func (m *Manager) Invalidate() { m.mu.Lock(); defer m.mu.Unlock(); m.checked = time.Time{}; m.epoch++ }
func (m *Manager) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	clear(m.scopes)
	clear(m.held)
	clear(m.verifiedOrgs)
	m.personalOrgID = ""
	m.sessions = SessionScopes{}
	m.unowned = false
	m.account = ""
	m.checked = time.Time{}
	m.epoch++
}
func (m *Manager) Run(ctx context.Context) {
	ticker := time.NewTicker(RotationPollInterval)
	defer ticker.Stop()
	problems := problemLog{logger: m.cfg.Logger}
	for {
		callCtx, cancel := context.WithTimeout(ctx, syncTimeout)
		_ = m.Sync(callCtx)
		cancel()
		if ctx.Err() == nil {
			problems.observe(m.Status().Problems())
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-m.refresh:
		}
	}
}

// Sync refreshes every scope's keys and records the outcome for Status.
func (m *Manager) Sync(ctx context.Context) error {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()
	snapshot, scopes, err := m.sync(ctx)
	m.recordStatus(scopes, snapshot.Routing, err)
	return err
}

func (m *Manager) sync(ctx context.Context) (Snapshot, []ScopeStatus, error) {
	m.mu.RLock()
	epoch := m.epoch
	m.mu.RUnlock()
	if m.cfg.Roster == nil || m.cfg.Remote == nil {
		return Snapshot{}, nil, errors.New("content key dependencies unavailable")
	}
	snapshot, err := m.cfg.Roster.Snapshot(ctx)
	if err != nil {
		if errors.Is(err, ErrUnowned) {
			m.mu.Lock()
			if m.epoch == epoch {
				m.unowned = true
				m.markCheckedLocked(false)
			}
			m.mu.Unlock()
		}
		return Snapshot{}, nil, err
	}
	id := snapshot.Identity
	if id.Account == "" || id.DeviceID == "" || id.SealingKey == nil || len(id.SigningKey) != ed25519.PrivateKeySize {
		return snapshot, nil, errors.New("content key device identity unavailable")
	}
	stored, err := m.storedHeld(id.Account)
	if err != nil {
		return snapshot, nil, err
	}
	m.mu.Lock()
	if m.epoch != epoch {
		m.mu.Unlock()
		return snapshot, nil, errors.New("content key identity changed during snapshot")
	}
	if m.account != id.Account {
		clear(m.scopes)
		clear(m.held)
		clear(m.verifiedOrgs)
		m.personalOrgID = ""
		m.sessions = SessionScopes{}
		m.account = id.Account
	}
	for _, scope := range stored {
		m.held[scope] = true
	}
	m.mu.Unlock()

	next := make(map[Scope]scopeKeys, len(snapshot.Scopes))
	statuses := make([]ScopeStatus, 0, len(snapshot.Scopes))
	var syncErrors []error
	for _, roster := range snapshot.Scopes {
		keys, err := m.syncScope(ctx, id, roster)
		if err != nil {
			err = fmt.Errorf("sync content keys for %s: %w", roster.Scope.ID, err)
			syncErrors = append(syncErrors, err)
		}
		keys.verifiedRoster = roster.VerifiedRoster
		next[roster.Scope] = keys
		statuses = append(statuses, ScopeStatus{Scope: roster.Scope, Ready: keys.ready, Legacy: keys.legacy, Recipients: sealingRecipients(roster), Err: err})
	}
	if err := m.persistHeld(id.Account, next); err != nil {
		return snapshot, statuses, err
	}
	keysGained, err := m.commitSync(snapshot.Sessions, next, epoch)
	if err != nil {
		return snapshot, statuses, err
	}
	if keysGained && m.cfg.OnKeysAvailable != nil {
		m.cfg.OnKeysAvailable()
	}
	return snapshot, statuses, errors.Join(syncErrors...)
}

func (m *Manager) commitSync(sessions SessionScopes, next map[Scope]scopeKeys, epoch uint64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.epoch != epoch {
		return false, errors.New("content key roster changed during synchronization")
	}
	opened := false
	for scope, keys := range next {
		was := m.scopes[scope]
		opened = opened || (keys.ready || keys.legacy) && !was.ready && !was.legacy
	}
	keysGained := scopesGainedKeys(m.scopes, next) || (sessions.UserID != "" && sessions.UserID != m.sessions.UserID)
	m.scopes = next
	for scope, keys := range next {
		if len(keys.keys) > 0 {
			m.held[scope] = true
		}
		if scope.Kind == contentkey.ScopeOrganization && keys.verifiedRoster {
			m.verifiedOrgs[scope.ID] = true
		}
	}
	if pid := sessions.PersonalOrganizationID; pid != "" && m.personalOrgID == "" && !m.verifiedOrgs[pid] && !m.held[Scope{Kind: contentkey.ScopeOrganization, ID: pid}] {
		m.personalOrgID = pid
	}
	m.sessions = sessions
	m.unowned = false
	m.markCheckedLocked(opened)
	return keysGained, nil
}

func scopesGainedKeys(previous, next map[Scope]scopeKeys) bool {
	for scope, keys := range next {
		was := previous[scope].keys
		for version := range keys.keys {
			if _, ok := was[version]; !ok {
				return true
			}
		}
	}
	return false
}

// storedHeld loads the persisted held scopes when the account is not yet loaded; a read failure fails the sync closed.
func (m *Manager) storedHeld(account string) ([]Scope, error) {
	m.mu.RLock()
	loaded := m.account == account
	m.mu.RUnlock()
	if loaded || m.cfg.Held == nil {
		return nil, nil
	}
	scopes, err := m.cfg.Held.HeldScopes(account)
	if err != nil {
		return nil, fmt.Errorf("load held content key scopes: %w", err)
	}
	return scopes, nil
}

// persistHeld records newly held scopes before the sync commits them, so no key is usable until a restart would remember it.
func (m *Manager) persistHeld(account string, next map[Scope]scopeKeys) error {
	if m.cfg.Held == nil {
		return nil
	}
	m.mu.RLock()
	var scopes []Scope
	for scope, keys := range next {
		if len(keys.keys) > 0 && !m.held[scope] {
			scopes = append(scopes, scope)
		}
	}
	m.mu.RUnlock()
	if len(scopes) == 0 {
		return nil
	}
	if err := m.cfg.Held.MarkHeldScopes(account, scopes); err != nil {
		return fmt.Errorf("persist held content key scopes: %w", err)
	}
	return nil
}
func authorize(roster ScopeRoster) contentkey.AuthorizeFunc {
	return func(signer string, ref contentkey.KeyRef) (ed25519.PublicKey, error) {
		if ref.ScopeKind == roster.Scope.Kind && ref.ScopeID == roster.Scope.ID {
			for _, d := range roster.Devices {
				if d.ID == signer && d.CanWrap && len(d.SigningKey) == ed25519.PublicKeySize {
					return d.SigningKey, nil
				}
			}
		}
		return nil, errors.New("content key signer is not authorized for scope")
	}
}
func (m *Manager) previous(scope Scope) scopeKeys {
	m.mu.RLock()
	defer m.mu.RUnlock()
	previous := m.scopes[scope]
	out := scopeKeys{keys: make(map[uint32][]byte), latest: previous.latest, legacy: previous.legacy}
	for version, key := range previous.keys {
		out.keys[version] = bytes.Clone(key)
	}
	return out
}
func (m *Manager) load(ctx context.Context, id Identity, roster ScopeRoster, current uint32) (scopeKeys, error) {
	out := m.previous(roster.Scope)
	wraps, err := m.cfg.Remote.List(ctx, roster.Scope, id.DeviceID)
	if err != nil {
		return out, err
	}
	for _, w := range wraps {
		key, err := contentkey.Unwrap(w, id.DeviceID, id.SealingKey, authorize(roster))
		if err != nil {
			if w.Ref.ScopeKind == roster.Scope.Kind && w.Ref.ScopeID == roster.Scope.ID && w.RecipientDeviceID == id.DeviceID && w.Ref.Version < current {
				continue
			}
			return out, err
		}
		if previous, ok := out.keys[w.Ref.Version]; ok && !bytes.Equal(previous, key) {
			return out, errors.New("conflicting content key version")
		}
		out.keys[w.Ref.Version] = key
		if w.Ref.Version > out.latest {
			out.latest = w.Ref.Version
		}
	}
	return out, nil
}
func (m *Manager) mint(ctx context.Context, id Identity, roster ScopeRoster, latest uint32) (uint32, error) {
	if latest >= math.MaxInt32 {
		return 0, errors.New("content key version exhausted")
	}
	version := latest + 1
	key, err := contentkey.NewKey()
	if err != nil {
		return 0, err
	}
	err = m.publishVersion(ctx, id, roster, version, key)
	if err != nil && !errors.Is(err, ErrAlreadyExists) {
		return 0, err
	}
	return version, nil
}

// syncScope falls back to the previous keys on failure, keeping legacy only when the attempt saw no key.
// A scope whose roster failed verification keeps its previous keys for reading but seals nothing.
func (m *Manager) syncScope(ctx context.Context, id Identity, roster ScopeRoster) (scopeKeys, error) {
	if roster.Err != nil {
		keys := m.previous(roster.Scope)
		keys.legacy = false
		return keys, roster.Err
	}
	var remote Rotation
	keys, err := m.syncScopeKeys(ctx, id, roster, &remote)
	if err != nil {
		seen := keys.latest > 0 || remote.Latest > 0 || remote.Due
		keys = m.previous(roster.Scope)
		keys.legacy = keys.legacy && !seen
	}
	return keys, err
}
func (m *Manager) syncScopeKeys(ctx context.Context, id Identity, roster ScopeRoster, remote *Rotation) (scopeKeys, error) {
	rotation := m.userRotation
	if roster.Scope.Kind == contentkey.ScopeOrganization {
		rotation = func(ctx context.Context, roster ScopeRoster) (Rotation, error) {
			return m.cfg.Remote.Rotation(ctx, roster.Scope.ID)
		}
	}
	state, err := rotation(ctx, roster)
	*remote = state
	if err != nil {
		return scopeKeys{}, err
	}
	minted := uint32(0)
	if roster.CanMint && (state.Latest == 0 || state.Due) {
		minted, err = m.mint(ctx, id, roster, state.Latest)
		if err != nil {
			return scopeKeys{}, err
		}
		state = Rotation{Latest: minted}
		*remote = state
	}
	keys, err := m.load(ctx, id, roster, state.Latest)
	if err != nil {
		return keys, err
	}
	// Another minter of the user key can win without knowing this device yet, which then waits.
	if minted > 0 && keys.keys[minted] == nil && roster.Scope.Kind == contentkey.ScopeOrganization {
		return keys, errors.New("published content key not readable by minter")
	}
	if err = m.wrapMissing(ctx, id, roster, keys); err != nil {
		return keys, err
	}
	keys.ready = keys.latest > 0
	if roster.Scope.Kind == contentkey.ScopeOrganization {
		state, err = m.cfg.Remote.Rotation(ctx, roster.Scope.ID)
		*remote = state
		if err != nil {
			return keys, err
		}
		keys.ready = keys.ready && !state.Due && keys.latest == state.Latest
	}
	if keys.ready {
		keys.ready, err = m.recipientsActive(ctx, roster, keys.latest)
	}
	keys.legacy = err == nil && keys.latest == 0 && state.Latest == 0 && !state.Due
	return keys, err
}

// userRotation is the newest version of the user scope's key that bosso holds for
// any device that is or was on the roster, and whether a removed device can open
// it. The roster is append-only, so these are every device a version could ever
// have been wrapped to.
//
// The roster marks every active daemon whose roster sealing key is its own as a
// minter, so no single machine has to survive to mint the first key or the one
// after a removal. Concurrent mints each wrap to every sealing device on an
// append-only roster prefix, so their atomic batches share a recipient: bosso
// stores one, the others get ErrAlreadyExists and read the winner's wrap or wait
// for a holder to wrap the key to them. A minter that has not heard of a removal
// yet wraps to the removed device, which makes the next version due.
func (m *Manager) userRotation(ctx context.Context, roster ScopeRoster) (Rotation, error) {
	newest := func(devices []string) (uint32, error) {
		latest := uint32(0)
		for _, device := range devices {
			wraps, err := m.cfg.Remote.List(ctx, roster.Scope, device)
			if err != nil {
				return 0, err
			}
			for _, w := range wraps {
				latest = max(latest, w.Ref.Version)
			}
		}
		return latest, nil
	}
	ids := make([]string, 0, len(roster.Devices))
	for _, d := range roster.Devices {
		ids = append(ids, d.ID)
	}
	active, err := newest(ids)
	if err != nil {
		return Rotation{}, err
	}
	removed, err := newest(roster.Revoked)
	if err != nil {
		return Rotation{}, err
	}
	return Rotation{Latest: max(active, removed), Due: removed > 0 && removed >= active}, nil
}

func (m *Manager) publishVersion(ctx context.Context, id Identity, roster ScopeRoster, version uint32, key []byte) error {
	var wraps []contentkey.WrappedKey
	own := false
	ref := contentkey.KeyRef{ScopeKind: roster.Scope.Kind, ScopeID: roster.Scope.ID, Version: version}
	for _, d := range roster.Devices {
		if len(d.SealingKey) != 32 {
			continue
		}
		w, err := contentkey.Wrap(key, ref, d.ID, d.SealingKey, id.DeviceID, id.SigningKey)
		if err != nil {
			return err
		}
		wraps = append(wraps, w)
		own = own || d.ID == id.DeviceID
	}
	if !own {
		return ErrNoSealingKey
	}
	// A new version must commit all recipients atomically. Recipient snapshots can
	// differ between minters, so a per-batch recipient anchor cannot elect a winner.
	if len(wraps) > 512 {
		return errors.New("content key mint exceeds atomic publish limit of 512 recipients")
	}
	return m.cfg.Remote.Publish(ctx, wraps)
}

func (m *Manager) wrapMissing(ctx context.Context, id Identity, roster ScopeRoster, keys scopeKeys) error {
	if _, err := authorize(roster)(id.DeviceID, contentkey.KeyRef{ScopeKind: roster.Scope.Kind, ScopeID: roster.Scope.ID, Version: 1}); err != nil {
		return nil
	}
	for _, d := range roster.Devices {
		if len(d.SealingKey) != 32 {
			continue
		}
		wraps, err := m.cfg.Remote.List(ctx, roster.Scope, d.ID)
		if err != nil {
			return err
		}
		present := make(map[uint32]bool)
		for _, w := range wraps {
			present[w.Ref.Version] = true
		}
		for version, key := range keys.keys {
			if present[version] {
				continue
			}
			ref := contentkey.KeyRef{ScopeKind: roster.Scope.Kind, ScopeID: roster.Scope.ID, Version: version}
			w, err := contentkey.Wrap(key, ref, d.ID, d.SealingKey, id.DeviceID, id.SigningKey)
			if err != nil {
				return err
			}
			if err = m.cfg.Remote.Publish(ctx, []contentkey.WrappedKey{w}); err != nil && !errors.Is(err, ErrAlreadyExists) {
				return err
			}
		}
	}
	return nil
}
func (m *Manager) recipientsActive(ctx context.Context, roster ScopeRoster, version uint32) (bool, error) {
	for _, id := range roster.Revoked {
		wraps, err := m.cfg.Remote.List(ctx, roster.Scope, id)
		if err != nil {
			return false, err
		}
		for _, w := range wraps {
			if w.Ref.Version == version {
				return false, nil
			}
		}
	}
	return true, nil
}
func (m *Manager) SealingKey(scope Scope) ([]byte, contentkey.KeyRef, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	keys := m.scopes[scope]
	if !m.freshLocked() || !keys.ready {
		return nil, contentkey.KeyRef{}, false
	}
	return bytes.Clone(keys.keys[keys.latest]), contentkey.KeyRef{ScopeKind: scope.Kind, ScopeID: scope.ID, Version: keys.latest}, true
}
func (m *Manager) Key(ref contentkey.KeyRef) ([]byte, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	key, ok := m.scopes[Scope{ref.ScopeKind, ref.ScopeID}].keys[ref.Version]
	return bytes.Clone(key), ok
}
