// Package sealtest exports an end-to-end test harness over bossd's real
// contentkeys.Manager and upstream.StreamClient without exposing any
// services/bossd/internal types.
package sealtest

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossd/internal/contentkeys"
)

// Device holds a test device's real Ed25519 signing key and X25519 sealing key.
type Device struct {
	ID         string
	Account    string
	SigningKey ed25519.PrivateKey
	SealingKey *ecdh.PrivateKey
	CanWrap    bool
}

func NewDevice(id, account string, canWrap bool) (*Device, error) {
	if id == "" {
		return nil, errors.New("sealtest: device id is required")
	}
	_, signPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("sealtest: generate signing key: %w", err)
	}
	sealPriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("sealtest: generate sealing key: %w", err)
	}
	return &Device{
		ID:         id,
		Account:    account,
		SigningKey: signPriv,
		SealingKey: sealPriv,
		CanWrap:    canWrap,
	}, nil
}

// SigningPublicKey returns a copy of the device's Ed25519 public key.
func (d *Device) SigningPublicKey() ed25519.PublicKey {
	if d == nil || len(d.SigningKey) != ed25519.PrivateKeySize {
		return nil
	}
	return bytes.Clone(d.SigningKey[ed25519.SeedSize:])
}

// SealingPublicKey returns a copy of the device's 32-byte X25519 public key.
func (d *Device) SealingPublicKey() []byte {
	if d == nil || d.SealingKey == nil {
		return nil
	}
	return bytes.Clone(d.SealingKey.PublicKey().Bytes())
}

func (d *Device) RosterMember(canWrap bool) RosterMember {
	return RosterMember{
		DeviceID:   d.ID,
		SigningKey: d.SigningPublicKey(),
		SealingKey: d.SealingPublicKey(),
		CanWrap:    canWrap,
	}
}

type RosterMember struct {
	DeviceID   string
	SigningKey ed25519.PublicKey
	SealingKey []byte
	CanWrap    bool
}

type ScopeRoster struct {
	ScopeKind      pb.ContentKeyScope
	ScopeID        string
	Devices        []RosterMember
	Revoked        []string
	CanMint        bool
	VerifiedRoster bool
}

type InMemoryRosterConfig struct {
	Identity               *Device
	UserID                 string
	PersonalOrganizationID string
	Repositories           map[string]string
	Scopes                 []ScopeRoster
}

// InMemoryRoster is a thread-safe in-memory roster backing bossd's real
// contentkeys.Manager.
type InMemoryRoster struct {
	mu                     sync.RWMutex
	identity               *Device
	userID                 string
	personalOrganizationID string
	repositories           map[string]string
	scopes                 []ScopeRoster
}

func NewInMemoryRoster(cfg InMemoryRosterConfig) *InMemoryRoster {
	repos := make(map[string]string, len(cfg.Repositories))
	for origin, orgID := range cfg.Repositories {
		repos[vcs.CanonicalRepoURL(origin)] = orgID
	}
	scopes := make([]ScopeRoster, len(cfg.Scopes))
	for i, s := range cfg.Scopes {
		scopes[i] = cloneScopeRoster(s)
	}
	return &InMemoryRoster{
		identity:               cfg.Identity,
		userID:                 cfg.UserID,
		personalOrganizationID: cfg.PersonalOrganizationID,
		repositories:           repos,
		scopes:                 scopes,
	}
}

// SetScope adds or replaces the scope roster matching scope.ScopeKind and scope.ScopeID.
func (r *InMemoryRoster) SetScope(scope ScopeRoster) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cloned := cloneScopeRoster(scope)
	for i, existing := range r.scopes {
		if existing.ScopeKind == scope.ScopeKind && existing.ScopeID == scope.ScopeID {
			r.scopes[i] = cloned
			return
		}
	}
	r.scopes = append(r.scopes, cloned)
}

// UpdateScopeDevices updates the active devices and revoked device IDs on an
// existing scope roster (for example, after revoking a member's device).
func (r *InMemoryRoster) UpdateScopeDevices(kind pb.ContentKeyScope, scopeID string, devices []RosterMember, revoked []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.scopes {
		if r.scopes[i].ScopeKind == kind && r.scopes[i].ScopeID == scopeID {
			r.scopes[i].Devices = cloneRosterMembers(devices)
			r.scopes[i].Revoked = slices.Clone(revoked)
			return
		}
	}
}

func (r *InMemoryRoster) SetRepositoryOrganization(originURL, organizationID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.repositories == nil {
		r.repositories = make(map[string]string)
	}
	r.repositories[vcs.CanonicalRepoURL(originURL)] = organizationID
}

func cloneScopeRoster(s ScopeRoster) ScopeRoster {
	return ScopeRoster{
		ScopeKind:      s.ScopeKind,
		ScopeID:        s.ScopeID,
		Devices:        cloneRosterMembers(s.Devices),
		Revoked:        slices.Clone(s.Revoked),
		CanMint:        s.CanMint,
		VerifiedRoster: s.VerifiedRoster,
	}
}

func cloneRosterMembers(members []RosterMember) []RosterMember {
	out := make([]RosterMember, len(members))
	for i, m := range members {
		out[i] = RosterMember{
			DeviceID:   m.DeviceID,
			SigningKey: bytes.Clone(m.SigningKey),
			SealingKey: bytes.Clone(m.SealingKey),
			CanWrap:    m.CanWrap,
		}
	}
	return out
}

type rosterAdapter struct {
	roster *InMemoryRoster
}

func (a rosterAdapter) Snapshot(_ context.Context) (contentkeys.Snapshot, error) {
	if a.roster == nil {
		return contentkeys.Snapshot{}, errors.New("sealtest: roster is nil")
	}
	a.roster.mu.RLock()
	defer a.roster.mu.RUnlock()
	if a.roster.identity == nil {
		return contentkeys.Snapshot{}, errors.New("sealtest: roster identity is nil")
	}
	scopes := make([]contentkeys.ScopeRoster, len(a.roster.scopes))
	for i, s := range a.roster.scopes {
		devices := make([]contentkeys.Device, len(s.Devices))
		for j, d := range s.Devices {
			devices[j] = contentkeys.Device{
				ID:         d.DeviceID,
				SigningKey: bytes.Clone(d.SigningKey),
				SealingKey: bytes.Clone(d.SealingKey),
				CanWrap:    d.CanWrap,
			}
		}
		scopes[i] = contentkeys.ScopeRoster{
			Scope: contentkeys.Scope{
				Kind: contentkey.ScopeKind(s.ScopeKind),
				ID:   s.ScopeID,
			},
			Devices:        devices,
			Revoked:        slices.Clone(s.Revoked),
			CanMint:        s.CanMint,
			VerifiedRoster: s.VerifiedRoster,
		}
	}
	repos := make(map[string]string, len(a.roster.repositories))
	for k, v := range a.roster.repositories {
		repos[k] = v
	}
	return contentkeys.Snapshot{
		Identity: contentkeys.Identity{
			DeviceID:   a.roster.identity.ID,
			Account:    a.roster.identity.Account,
			SigningKey: bytes.Clone(a.roster.identity.SigningKey),
			SealingKey: a.roster.identity.SealingKey,
		},
		Scopes: scopes,
		Sessions: contentkeys.SessionScopes{
			UserID:                 a.roster.userID,
			PersonalOrganizationID: a.roster.personalOrganizationID,
			Repositories:           repos,
		},
	}, nil
}

type inMemoryHeldStore struct {
	mu     sync.Mutex
	scopes map[string]map[contentkeys.Scope]bool
}

func newInMemoryHeldStore() *inMemoryHeldStore {
	return &inMemoryHeldStore{
		scopes: make(map[string]map[contentkeys.Scope]bool),
	}
}

func (s *inMemoryHeldStore) HeldScopes(account string) ([]contentkeys.Scope, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := s.scopes[account]
	out := make([]contentkeys.Scope, 0, len(held))
	for scope := range held {
		out = append(out, scope)
	}
	return out, nil
}

func (s *inMemoryHeldStore) MarkHeldScopes(account string, scopes []contentkeys.Scope) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := s.scopes[account]
	if held == nil {
		held = make(map[contentkeys.Scope]bool)
		s.scopes[account] = held
	}
	for _, scope := range scopes {
		held[scope] = true
	}
	return nil
}
