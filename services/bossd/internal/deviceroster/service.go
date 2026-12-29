package deviceroster

import (
	"context"
	"crypto/ed25519"
	"errors"
	"sort"
	"sync"
	"time"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"
)

var (
	ErrHeadMismatch = errors.New("device roster head changed")
	ErrNotMember    = errors.New("daemon is not an active roster member")
	ErrRevoked      = errors.New("device is revoked on the verified roster")
	// ErrNoOwner means no account is registered to own this daemon's roster.
	ErrNoOwner = errors.New("registered roster owner identity unavailable")
)

const (
	Member     = "member"
	NotMember  = "not-member"
	Unverified = "unverified"
	// ResetPending means the account's roster was reset past this daemon's
	// pin. The daemon is not a member until a person trusts the reset.
	ResetPending = "reset_pending"
)

// Listing is what the cloud holds of a roster.
type Listing struct {
	// Records are the entries from the sequence number asked for.
	Records []core.Record
	Head    *core.Head
	// NewDevicePolicy is unverified, and nil when nobody changed it.
	NewDevicePolicy *core.SignedNewDevicePolicy
}

type Remote interface {
	List(context.Context, uint64) (Listing, error)
	Append(context.Context, core.Record, *core.Head) error
}

type Store interface {
	Get(context.Context) (domain.DeviceRosterSnapshot, error)
	Set(context.Context, domain.DeviceRosterSnapshot) error
}

type Scope struct {
	UserID string
	// AccountScope comes from the locally sent login, so cloud IDs cannot reset pins.
	AccountScope string
}

type Config struct {
	UserScope               string
	ResolveScope            func() Scope
	StoreForScope           func(string) Store
	DaemonID                string
	OnChange                func()
	SealingPublicKey        []byte
	ResolveSealingPublicKey func() ([]byte, error)
	IdentityKey             ed25519.PrivateKey
	Remote                  Remote
	JoinRemote              JoinRemote
	Store                   Store
	Logger                  zerolog.Logger
	CarryOver               func(context.Context) ([]core.Device, error)
	RegisterBrowser         func(context.Context, core.JoinPayload) (BrowserRegistration, error)
	OrgAdminSigningKey      func(ctx context.Context, organizationID, approverUserID, deviceID string) (ed25519.PublicKey, error)
	// JoinLabel names this machine in its automatic join request; empty uses the hostname.
	JoinLabel string
	// OnResetTrusted runs after a person trusts a roster reset, to drop
	// content keys held under the previous epoch.
	OnResetTrusted func()
}

type BrowserRegistration struct {
	ID                     string
	SigningPub, SealingPub []byte
}

type Status struct {
	State   string
	Head    core.Head
	HasHead bool
	Reason  string
	// PendingReset is set with State ResetPending.
	PendingReset *core.Reset
}

type Service struct {
	cfg      Config
	joins    joinState
	id       string
	syncMu   sync.Mutex
	loaded   bool
	scope    Scope
	snapshot domain.DeviceRosterSnapshot
	mu       sync.RWMutex
	roster   *core.Roster
	letsIn   bool
	// firstListed says when this computer first listed each request it may be
	// letting in, so that a person is asked only once that took too long.
	firstListed map[string]time.Time
	rosterScope Scope
	status      Status
	subscribers map[string]map[chan struct{}]struct{}
	pending     map[string]struct{}
	refresh     chan struct{}
	joinCheck   chan struct{}
	// syncErr is the last periodic sync's error, nil after a clean sync.
	syncErr error
}

func New(cfg Config) (*Service, error) {
	if (cfg.UserScope == "" && cfg.ResolveScope == nil) || cfg.DaemonID == "" || len(cfg.IdentityKey) != ed25519.PrivateKeySize || cfg.Remote == nil || (cfg.Store == nil && cfg.StoreForScope == nil) {
		return nil, errors.New("device roster dependencies unavailable")
	}
	cfg.IdentityKey = append(ed25519.PrivateKey(nil), cfg.IdentityKey...)
	id, err := core.DeviceID(ed25519.PublicKey(cfg.IdentityKey[ed25519.SeedSize:]))
	if err != nil {
		return nil, err
	}
	return &Service{joins: joinState{requester: make(map[string]joinExchange), approver: make(map[string]joinExchange)}, cfg: cfg, id: id, status: Status{State: Unverified}, subscribers: make(map[string]map[chan struct{}]struct{}), pending: make(map[string]struct{}), refresh: make(chan struct{}, 1), joinCheck: make(chan struct{}, 1)}, nil
}

func (s *Service) Status() Status { s.mu.RLock(); defer s.mu.RUnlock(); return s.status }

// SyncError is the last periodic sync's error, nil after a clean sync or before the first.
func (s *Service) SyncError() error { s.mu.RLock(); defer s.mu.RUnlock(); return s.syncErr }

// SetOrganizationAdminSigningKey wires the verified organization-roster admin key lookup
// after both deviceRoster and organizationRoster are constructed.
func (s *Service) SetOrganizationAdminSigningKey(fn func(ctx context.Context, organizationID, approverUserID, deviceID string) (ed25519.PublicKey, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.OrgAdminSigningKey = fn
}

func (s *Service) orgAdminSigningKey() func(ctx context.Context, organizationID, approverUserID, deviceID string) (ed25519.PublicKey, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.OrgAdminSigningKey
}

func (s *Service) RequestSync() {
	select {
	case s.refresh <- struct{}{}:
	default:
	}
}

func (s *Service) Invalidate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.subscribers {
		s.revokeSubscribers(id)
	}
	// Cloud-reported user ID changes must not reopen legacy approval fallback.
	if s.cfg.ResolveScope != nil && s.cfg.ResolveScope().AccountScope != s.rosterScope.AccountScope {
		s.roster = nil
		s.rosterScope = Scope{}
	}
	s.status = Status{State: Unverified}
	clear(s.pending)
}

func (s *Service) RecordJoinRequest(id string) {
	if id == "" {
		return
	}
	s.mu.Lock()
	s.pending[id] = struct{}{}
	s.mu.Unlock()
	select {
	case s.joinCheck <- struct{}{}:
	default:
	}
}

func (s *Service) PendingJoinRequests() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids := make([]string, 0, len(s.pending))
	for id := range s.pending {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	joinTicker := time.NewTicker(time.Second)
	defer joinTicker.Stop()
	syncRoster := func() {
		callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		err := s.Sync(callCtx)
		if ctx.Err() == nil {
			s.mu.Lock()
			s.syncErr = err
			s.mu.Unlock()
		}
		if s.Status().State == Member {
			s.processJoins(callCtx)
		}
		s.ensureJoinRequest(callCtx)
		s.logApprovalWait()
	}
	syncRoster()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			syncRoster()
		case <-s.refresh:
			syncRoster()
		case <-s.joinCheck:
			if s.Status().State == Member {
				callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
				s.processJoins(callCtx)
				cancel()
			}
		case <-joinTicker.C:
			callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			s.pollJoins(callCtx)
			s.ensureJoinRequest(callCtx)
			cancel()
			s.logApprovalWait()
		}
	}
}

func (s *Service) Sync(ctx context.Context) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if err := s.syncLocked(ctx); err != nil {
		return err
	}
	if err := s.publishSealingKeyLocked(ctx); err != nil {
		s.cfg.Logger.Warn().Err(err).Msg("publishing this daemon's sealing key on the device roster failed; retrying on the next sync")
	}
	return s.carryOverLocked(ctx)
}

func (s *Service) failure(err error) error {
	s.mu.Lock()
	s.status.State = Unverified
	s.status.Reason = err.Error()
	s.mu.Unlock()
	s.cfg.Logger.Error().Err(err).Msg("device roster sync rejected; retaining last verified roster")
	return err
}

func snapshotRecords(snapshot domain.DeviceRosterSnapshot) []core.Record {
	records := make([]core.Record, 0, len(snapshot.Entries))
	for _, e := range snapshot.Entries {
		records = append(records, core.Record{Entry: e.Entry, Signature: e.Signature})
	}
	return records
}

func snapshotHead(snapshot domain.DeviceRosterSnapshot) *core.Head {
	if snapshot.Head == nil {
		return nil
	}
	return &core.Head{Seq: snapshot.Head.Seq, Hash: snapshot.Head.EntryHash}
}
