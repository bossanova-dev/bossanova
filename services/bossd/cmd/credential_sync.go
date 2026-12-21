package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/recurser/bossalib/agentcred"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	server "github.com/recurser/bossd/api/daemon"
	"github.com/recurser/bossd/api/upstream"
	"github.com/recurser/bossd/internal/credsync"
	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog/log"
)

type daemonCredentialSync struct {
	w                *daemonWiring
	remote           *upstream.CredentialRemote
	daemonID, userID string
	mu               sync.Mutex
	cachedEngine     *credsync.Engine
	cachedDeviceKey  string
	// holds outlives the engine, which is rebuilt when the device key changes.
	holds         *credsync.ProfileHolds
	loadDeviceKey func(string) (*ecdh.PrivateKey, error)
}

func (s *daemonCredentialSync) engine(ctx context.Context) (*credsync.Engine, error) {
	loadKey := s.loadDeviceKey
	if loadKey == nil {
		loadKey = upstream.LoadDeviceKey
	}
	key, err := loadKey(s.daemonID)
	if err != nil {
		return nil, err
	}
	if s.cachedEngine != nil && s.cachedDeviceKey == string(key.PublicKey().Bytes()) {
		return s.cachedEngine, nil
	}
	devices, err := s.remote.ListDevices(ctx)
	if err != nil {
		return nil, err
	}
	trust := upstream.CredentialTrust{Namespace: s.userID + "\x00" + s.daemonID}
	bootstrap, err := credsync.FindBootstrap(devices, credsync.RosterPins(trust.PinnedIdentity, daemonCredentialRoster{w: s.w}))
	if err != nil {
		return nil, err
	}
	identityKey, err := upstream.LoadDaemonIdentityKey(s.daemonID)
	if err != nil {
		return nil, err
	}
	s.cachedDeviceKey = string(key.PublicKey().Bytes())
	s.cachedEngine = credsync.NewEngine(credsync.Config{UserID: s.userID, DaemonID: s.daemonID, BootstrapDaemonID: bootstrap.RootDaemonID, DeviceKey: key, IdentityKey: identityKey, Roster: daemonCredentialRoster{w: s.w}, Holds: s.holds}, s.remote, s, trust)
	return s.cachedEngine, nil
}
func (s *daemonCredentialSync) Receive(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, err := s.engine(ctx)
	if err != nil {
		return err
	}
	return e.Receive(ctx, id)
}
func (s *daemonCredentialSync) Publish(ctx context.Context, id, local string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, err := s.engine(ctx)
	if err != nil {
		return err
	}
	return e.Publish(ctx, id, local)
}
func (s *daemonCredentialSync) DevicesChanged(ctx context.Context, revoked string) error {
	if s.w.deviceRoster != nil {
		defer s.w.deviceRoster.RequestSync()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e, err := s.engine(ctx)
	if err != nil {
		return err
	}
	if revoked != "" {
		return e.Roll(ctx, revoked)
	}
	return e.EnsureCredentialKey(ctx)
}
func (s *daemonCredentialSync) Lookup(ctx context.Context, id string) (credsync.LocalCredential, error) {
	rows, err := s.w.accounts.List(ctx)
	if err != nil {
		return credsync.LocalCredential{}, err
	}
	for _, a := range rows {
		if a.SyncedAgentAccountID == id {
			return credsync.LocalCredential{LocalID: a.ID, SyncedCredentialVersion: a.SyncedCredentialVersion, IsAuthInvalid: a.AuthCheck.IsAuthInvalid()}, nil
		}
	}
	return credsync.LocalCredential{}, credsync.ErrNotFound
}
func (s *daemonCredentialSync) Read(_ context.Context, id string) ([]byte, error) {
	return s.w.accountCreds.Load(id)
}

func (s *daemonCredentialSync) SetVersion(ctx context.Context, id string, v int64) error {
	return s.w.accounts.SetCredentialVersion(ctx, id, v)
}
func (s *daemonCredentialSync) Install(ctx context.Context, meta credsync.AgentAccountMetadata, blob []byte, v int64) (installErr error) {
	// The engine opens only blobs whose authenticated kind matches their
	// contents, so a profile arrives here only from a peer that knows profiles.
	// This daemon still decides for itself: a profile installs only through the
	// pool check, and a plain credential never lands on a pool account.
	if agentcred.DeclaresUpstreamProfile(blob) {
		return s.installUpstreamProfile(ctx, meta, blob, v)
	}
	if meta.Provider == "claude" && agentcred.IsUpstreamProfileBlob(blob) {
		return errMalformedUpstreamProfile
	}
	return s.installCredential(ctx, meta, nil, blob, v)
}

// installCredential links or creates the local row for a synced account and
// saves its credential. pool is nil for every provider credential and the
// profile for a third-party account, which places the new row in its pool.
func (s *daemonCredentialSync) installCredential(ctx context.Context, meta credsync.AgentAccountMetadata, pool *agentcred.UpstreamProfile, blob []byte, v int64) (installErr error) {
	created := false
	createdLocalID := ""
	defer func() {
		if created && installErr != nil {
			_ = s.w.accountCreds.Delete(createdLocalID)
			_ = s.w.accounts.Delete(ctx, createdLocalID)
		}
	}()
	local, err := s.Lookup(ctx, meta.SyncedAgentAccountID)
	if err != nil && !errors.Is(err, credsync.ErrNotFound) {
		return err
	}
	if err == nil {
		if local.SyncedCredentialVersion == 0 && !local.IsAuthInvalid {
			return nil
		}
		if local.SyncedCredentialVersion > v {
			return credsync.ErrRollback
		}
		if err := s.checkLinkedPool(ctx, local.LocalID, pool); err != nil {
			return err
		}
	} else {
		localID, createErr := s.createSyncedAccount(ctx, meta, pool)
		if createErr != nil {
			return createErr
		}
		local.LocalID = localID
		created = true
		createdLocalID = localID
	}
	return s.saveSyncedCredential(ctx, local.LocalID, created, blob, v)
}

func (s *daemonCredentialSync) createSyncedAccount(ctx context.Context, meta credsync.AgentAccountMetadata, pool *agentcred.UpstreamProfile) (string, error) {
	if meta.LabelUnavailable {
		return "", errors.New("credential sync: sealed account label unavailable")
	}
	poolName, poolBaseURL := "", ""
	if pool != nil {
		poolName, poolBaseURL = pool.Name, pool.BaseURL.String()
	}
	a, err := s.w.accounts.Create(ctx, domain.CreateAgentAccountParams{
		Provider:        domain.AgentAccountProvider(meta.Provider),
		Label:           meta.Label,
		Priority:        meta.Priority,
		UpstreamName:    poolName,
		UpstreamBaseURL: poolBaseURL,
	})
	if err != nil {
		return "", err
	}
	if err := s.w.accounts.SetSync(ctx, a.ID, meta.SyncedAgentAccountID, 1); err != nil {
		_ = s.w.accounts.Delete(ctx, a.ID)
		return "", err
	}
	status := domain.AgentAccountStatus(meta.DesiredStatus)
	if _, err := s.w.accounts.Update(ctx, a.ID, domain.UpdateAgentAccountParams{Status: &status}); err != nil {
		_ = s.w.accounts.Delete(ctx, a.ID)
		return "", err
	}
	return a.ID, nil
}

func (s *daemonCredentialSync) saveSyncedCredential(ctx context.Context, localID string, created bool, blob []byte, v int64) error {
	return s.w.accountCreds.WithCredentialLock(localID, func() error {
		current, err := s.w.accounts.Get(ctx, localID)
		if err != nil {
			return err
		}
		if current.SyncedCredentialVersion > v {
			return credsync.ErrRollback
		}
		if !created && current.SyncedCredentialVersion == 0 && !current.AuthCheck.IsAuthInvalid() {
			return nil
		}
		if err := s.w.accountCreds.Save(localID, blob); err != nil {
			return err
		}
		if err := s.w.accounts.SetCredentialVersion(ctx, localID, v); err != nil {
			return err
		}
		if err := s.w.accounts.MarkAuthCheckCleared(ctx, localID); err != nil {
			return err
		}
		s.w.streamBus.Publish(upstream.StreamEvent{AgentAccounts: &upstream.AgentAccountsEvent{}})
		return nil
	})
}

// The namespace is the authenticated issuer and subject shared by all user daemons.
func credentialUserNamespace(jwt string) string {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var c struct {
		Issuer  string `json:"iss"`
		Subject string `json:"sub"`
	}
	if json.Unmarshal(raw, &c) != nil || c.Subject == "" {
		return ""
	}
	return c.Issuer + "\x00" + c.Subject
}
func pinOwnCredentialIdentity(id string, key ed25519.PrivateKey) error {
	if len(key) != ed25519.PrivateKeySize {
		return fmt.Errorf("daemon identity unavailable")
	}
	return upstream.PinCredentialIdentity(id, ed25519.PublicKey(key[ed25519.SeedSize:]))
}

type daemonRefreshGate struct{ w *daemonWiring }

func (g daemonRefreshGate) synced(ctx context.Context, id string) (string, error) {
	a, err := g.w.accounts.Get(ctx, id)
	if err != nil {
		return "", err
	}
	if a.SyncedAgentAccountID != "" && g.w.credentialSync == nil {
		return "", errCredentialSyncUnavailable
	}
	return a.SyncedAgentAccountID, nil
}
func (g daemonRefreshGate) Receive(ctx context.Context, id string) error {
	return classifyRefreshGateError(g.receive(ctx, id))
}
func (g daemonRefreshGate) receive(ctx context.Context, id string) error {
	synced, err := g.synced(ctx, id)
	if err != nil || synced == "" {
		return err
	}
	err = g.w.credentialSync.Receive(ctx, synced)
	if errors.Is(err, credsync.ErrNotFound) {
		return nil
	}
	return err
}
func (g daemonRefreshGate) Acquire(ctx context.Context, id string, fingerprint []byte, attemptID string) (bool, error) {
	owned, err := g.acquire(ctx, id, fingerprint, attemptID)
	return owned, classifyRefreshGateError(err)
}
func (g daemonRefreshGate) acquire(ctx context.Context, id string, fingerprint []byte, attemptID string) (bool, error) {
	synced, err := g.synced(ctx, id)
	if err != nil {
		return false, err
	}
	if synced == "" {
		return true, nil
	}
	a, err := g.w.accounts.Get(ctx, id)
	if err != nil {
		return false, err
	}
	s := g.w.credentialSync
	expected := a.SyncedCredentialVersion
	if expected == 0 {
		s.mu.Lock()
		e, err := s.engine(ctx)
		if err == nil {
			expected, err = e.ResolveRefreshVersion(ctx, synced, id)
		}
		s.mu.Unlock()
		if err != nil {
			return false, err
		}
	}
	return s.remote.AcquireRefresh(ctx, synced, expected, fingerprint, attemptID)
}

type credentialCommandForwarder struct{ w *daemonWiring }

func (f credentialCommandForwarder) Receive(ctx context.Context, id string) error {
	if f.w.credentialSync == nil {
		return fmt.Errorf("credential sync unavailable")
	}
	return f.w.credentialSync.Receive(ctx, id)
}
func (f credentialCommandForwarder) DevicesChanged(ctx context.Context, id string) error {
	defer f.w.credentialDevices.RefreshReadiness(ctx)
	approveErr := f.w.credentialDevices.ApproveRosterMembers(ctx)
	if f.w.credentialSync == nil {
		return errors.Join(approveErr, fmt.Errorf("credential sync unavailable"))
	}
	return errors.Join(approveErr, f.w.credentialSync.DevicesChanged(ctx, id))
}

func (s *daemonCredentialSync) Reconnect(ctx context.Context) error {
	if err := s.DevicesChanged(ctx, ""); err != nil {
		return err
	}
	accounts, err := s.remote.ListAgentAccounts(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, a := range accounts {
		if !a.IsInScope {
			continue
		}
		local, err := s.Lookup(ctx, a.SyncedAgentAccountID)
		if err == nil && local.SyncedCredentialVersion == 0 {
			if err := s.Publish(ctx, a.SyncedAgentAccountID, local.LocalID); err != nil {
				errs = append(errs, err)
			}
		} else {
			if err := s.Receive(ctx, a.SyncedAgentAccountID); err != nil && !errors.Is(err, credsync.ErrNotFound) {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func (f credentialCommandForwarder) PublishLocal(ctx context.Context, id string) error {
	if f.w.credentialSync == nil {
		return nil
	}
	a, err := f.w.accounts.Get(ctx, id)
	if err != nil {
		return err
	}
	if a.SyncedAgentAccountID == "" || a.SyncedCredentialVersion != 0 {
		return nil
	}
	return f.w.credentialSync.Publish(ctx, a.SyncedAgentAccountID, id)
}

func (w *daemonWiring) wireCredentialDistribution(cfg *upstream.Config, client bossanovav1connect.OrchestratorServiceClient, sessionTokenHolder *upstream.SessionTokenHolder, identityKey ed25519.PrivateKey, authToken string) {
	w.trackerIssueLeaseUpstream = client
	w.proofCheckRuns = proofCheckRunClient{rpc: client}
	w.hostedProof = &hostedProofClient{rpc: client, token: sessionTokenHolder.Get, reviewOrigin: reviewAppOrigin(cfg.OrchestratorURL)}
	w.trackerIssueLeaseSessionToken = sessionTokenHolder.Get
	var remote *upstream.CredentialRemote
	if client != nil {
		remote = &upstream.CredentialRemote{Client: client, Token: sessionTokenHolder.Get}
		w.syncedAccountRemover = remote
	}
	namespace := credentialUserNamespace(authToken)
	var pinned credsync.PinLookup
	if namespace != "" {
		pinned = upstream.CredentialTrust{Namespace: namespace + "\x00" + cfg.DaemonID}.PinnedIdentity
	}
	w.credentialDevices = server.NewCredentialDeviceService(server.CredentialDeviceConfig{
		DaemonID: cfg.DaemonID, IdentityKey: identityKey, Client: client, PinnedIdentity: pinned, Roster: daemonCredentialRoster{w: w}, Logger: &log.Logger,
		LoadKey: upstream.LoadDeviceKey, RotateKey: upstream.RotateDeviceKey,
		SessionToken:   sessionTokenHolder.Get,
		PinIdentity:    upstream.PinCredentialIdentity,
		OnTrustChanged: w.onCredentialTrustChanged,
	})
	if namespace != "" && remote != nil {
		if err := pinOwnCredentialIdentity(cfg.DaemonID, identityKey); err != nil {
			log.Warn().Err(err).Msg("credential identity pin unavailable")
		}
		w.credentialSync = &daemonCredentialSync{w: w, remote: remote, daemonID: cfg.DaemonID, userID: namespace, holds: credsync.NewProfileHolds()}
	}
	w.credentialEnrollment = newCredentialEnrollmentWorker(w.enrollCredentialDevice, w.reconnectCredentialDistribution)
	w.credentialEnrollment.refresh = func(ctx context.Context) { w.credentialDevices.RefreshReadiness(ctx) }
	w.credentialEnrollment.interval = server.DefaultCredentialReadinessInterval
}

func (w *daemonWiring) onCredentialTrustChanged(ctx context.Context) {
	if w.deviceRoster != nil {
		if err := w.deviceRoster.Sync(ctx); err != nil {
			log.Warn().Err(err).Msg("device roster sync after trust confirmation deferred")
			w.deviceRoster.RequestSync()
		}
	}
	w.syncContentKeysForCredentials(ctx, "content keys sync after trust confirmation deferred")
	if w.credentialSync != nil {
		if err := w.credentialSync.Reconnect(ctx); err != nil {
			log.Warn().Err(err).Msg("credential sync after trust confirmation deferred")
		}
	}
}

func (w *daemonWiring) enrollCredentialDevice(ctx context.Context) error {
	if w.deviceRoster != nil {
		if err := w.deviceRoster.Sync(ctx); err != nil {
			return err
		}
	}
	if err := w.credentialDevices.EnsureEnrollment(ctx); err != nil {
		return err
	}
	return w.credentialDevices.ApproveRosterMembers(ctx)
}

func (w *daemonWiring) reconnectCredentialDistribution(ctx context.Context) error {
	if w.credentialSync == nil {
		return nil
	}
	w.syncContentKeysForCredentials(ctx, "content keys sync before credential reconnect deferred")
	return w.credentialSync.Reconnect(ctx)
}

func (w *daemonWiring) syncContentKeysForCredentials(ctx context.Context, msg string) {
	if w.contentKeys == nil {
		return
	}
	if err := w.contentKeys.Sync(ctx); err != nil {
		log.Warn().Err(err).Msg(msg)
		w.contentKeys.RequestSync()
	}
}

// PublishRefresh serializes with Receive and holds the credential lock in that
// same order. A concurrent operator reauthentication wins over a stale result.
func (g daemonRefreshGate) PublishRefresh(ctx context.Context, id string, blob []byte, consumed []byte) error {
	return classifyRefreshGateError(g.publishRefresh(ctx, id, blob, consumed))
}
func (g daemonRefreshGate) publishRefresh(ctx context.Context, id string, blob []byte, consumed []byte) error {
	synced, err := g.synced(ctx, id)
	if err != nil || synced == "" {
		return err
	}
	s := g.w.credentialSync
	s.mu.Lock()
	defer s.mu.Unlock()
	e, err := s.engine(ctx)
	if err != nil {
		return err
	}
	err = g.w.accountCreds.WithCredentialLock(id, func() error {
		current, err := g.w.accountCreds.Load(id)
		if err != nil {
			return err
		}
		if !bytes.Equal(current, blob) {
			return credsync.ErrConflict
		}
		a, err := g.w.accounts.Get(ctx, id)
		if err != nil {
			return err
		}
		if a.SyncedCredentialVersion == 0 {
			return s.remote.ReleaseRefresh(ctx, synced)
		}
		if err = e.PublishRefresh(ctx, synced, id, blob, consumed); err != nil {
			return err
		}
		return s.remote.ReleaseRefresh(ctx, synced)
	})
	if errors.Is(err, credsync.ErrCredentialReplaced) {
		if receiveErr := e.Receive(ctx, synced); receiveErr != nil {
			return receiveErr
		}
	}
	return err
}

// credentialProfileHolds is the sync engine's record of held profiles, or nil
// when credential sync is not configured.
func credentialProfileHolds(s *daemonCredentialSync) *credsync.ProfileHolds {
	if s == nil {
		return nil
	}
	return s.holds
}
