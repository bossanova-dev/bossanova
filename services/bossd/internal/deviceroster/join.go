package deviceroster

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"time"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/sqlutil"
)

var ErrJoin = errors.New("device join verification failed")

type ApproximateLocation struct {
	City             string
	Region           string
	CountryCode      string
	LatitudeDegrees  float64
	LongitudeDegrees float64
	NetworkPrefix    string
}

type JoinRequest struct {
	ID, Payload, DaemonID, State                          string
	RequesterUserID, RequesterDisplayName, RequesterEmail string
	RequesterDeviceLabel, RequesterDeviceKind             string
	RequesterLocation                                     *ApproximateLocation
	IsOtherUser                                           bool
	// IsSignedIn means a person signed in on the device that asks.
	IsSignedIn                                                bool
	OrganizationID, OrganizationName                          string
	OwnerApprovalSignature                                    []byte
	OwnerApproverDeviceID, OwnerApproverUserID                string
	Commit, ApproverSigningPub, RequesterNonce, ApproverNonce []byte
	ExpiresAt                                                 time.Time
	Code                                                      string
}
type JoinStep struct {
	Kind              string
	Value, SigningPub []byte
	DeviceID          string
}
type JoinRemote interface {
	Create(context.Context, string) (JoinRequest, error)
	List(context.Context) ([]JoinRequest, error)
	Get(context.Context, string) (JoinRequest, error)
	Respond(context.Context, string, JoinStep) (JoinRequest, error)
	// Complete says whether this computer let the device in by itself.
	Complete(ctx context.Context, id string, isLetInBySignIn bool) (JoinRequest, error)
}
type joinExchange struct {
	commit, approverPub, requesterNonce []byte
	payload                             string
	nonce                               []byte
	code                                string
	scope                               Scope
	expires                             time.Time
}
type joinState struct {
	mu                  sync.Mutex
	requester, approver map[string]joinExchange
	// declined is this daemon's request that a trusted device declined; while
	// set, the daemon does not ask again by itself.
	declined string
	// nextAttempt delays the next automatic request after a failed create.
	nextAttempt time.Time
	// logged is the approval-wait sentence last written to the log.
	logged string
}

func (s *Service) joinRemote() error {
	if s.cfg.JoinRemote == nil {
		return errors.New("device join unavailable; connect to Bossanova Cloud")
	}
	return nil
}
func (s *Service) currentScope() Scope {
	if s.cfg.ResolveScope != nil {
		return s.cfg.ResolveScope()
	}
	return Scope{UserID: s.cfg.UserScope, AccountScope: s.cfg.UserScope}
}

// RequestJoin asks the user's trusted devices to approve this daemon. It
// returns the daemon's open request when one exists, so the CLI and the
// daemon's own automatic request share one request and one code.
func (s *Service) RequestJoin(ctx context.Context, label string) (JoinRequest, error) {
	return s.requestJoin(ctx, label, true)
}

func (s *Service) requestJoin(ctx context.Context, label string, explicit bool) (JoinRequest, error) {
	remote := s.cfg.JoinRemote
	err := s.joinRemote()
	if err != nil {
		return JoinRequest{}, err
	}
	if err = s.Sync(ctx); err != nil {
		return JoinRequest{}, err
	}
	switch s.ApprovalWait().State {
	case "":
		if s.Status().State == Member {
			return JoinRequest{}, errors.New("this daemon is already a roster member")
		}
	case ApprovalRevoked:
		return JoinRequest{}, ErrRevoked
	case ApprovalDeclined:
		if !explicit {
			return JoinRequest{}, errors.New("join request declined; waiting for an explicit request")
		}
	case ApprovalWaiting:
	}
	if req, ok := s.liveOwnJoin(ctx); ok {
		return req, nil
	}
	id, err := sqlutil.NewID()
	if err != nil {
		return JoinRequest{}, err
	}
	sealingPublic, err := s.sealingPublicKey()
	if err != nil {
		return JoinRequest{}, err
	}
	payload, err := core.EncodeJoinPayload(core.JoinPayload{RequestID: id, DeviceKind: core.DeviceKindDaemon, SigningPub: ed25519.PublicKey(s.cfg.IdentityKey[ed25519.SeedSize:]), SealingPub: sealingPublic, Label: label})
	if err != nil {
		return JoinRequest{}, err
	}
	scope := s.currentScope()
	req, err := remote.Create(ctx, payload)
	if err != nil {
		return JoinRequest{}, err
	}
	if req.ID != id || req.Payload != payload || scope != s.currentScope() {
		return JoinRequest{}, ErrJoin
	}
	s.joins.mu.Lock()
	defer s.joins.mu.Unlock()
	// The relay cancels a device's earlier requests when it creates a new one.
	clear(s.joins.requester)
	s.joins.declined = ""
	s.joins.requester[id] = joinExchange{payload: payload, scope: scope, expires: req.ExpiresAt}
	return req, nil
}

func (s *Service) ListJoins(ctx context.Context) ([]JoinRequest, error) {
	remote := s.cfg.JoinRemote
	err := s.joinRemote()
	if err != nil {
		return nil, err
	}
	all, err := remote.List(ctx)
	if err != nil {
		return nil, err
	}
	// This daemon's own request is for another device to approve, never itself.
	joins := all[:0]
	beingLetIn := s.beingLetIn(all)
	for _, req := range all {
		if !s.isOwnJoin(req) && !beingLetIn[req.ID] {
			joins = append(joins, req)
		}
	}
	return joins, nil
}

func liveJoin(req JoinRequest) error {
	if req.ID == "" || req.ExpiresAt.IsZero() || !time.Now().Before(req.ExpiresAt) || req.State == "expired" || req.State == "canceled" {
		return fmt.Errorf("%w: request expired or canceled", ErrJoin)
	}
	return nil
}
func (s *Service) pruneJoins() {
	for _, m := range []map[string]joinExchange{s.joins.requester, s.joins.approver} {
		for id, v := range m {
			if !time.Now().Before(v.expires) || v.scope != s.currentScope() {
				delete(m, id)
			}
		}
	}
}
func (s *Service) ownJoin(id string, approver bool) (joinExchange, bool) {
	s.joins.mu.Lock()
	defer s.joins.mu.Unlock()
	m := s.joins.requester
	if approver {
		m = s.joins.approver
	}
	v, ok := m[id]
	if ok && (!time.Now().Before(v.expires) || v.scope != s.currentScope()) {
		delete(m, id)
		return joinExchange{}, false
	}
	return v, ok
}
func (s *Service) saveJoin(id string, v joinExchange, approver bool) {
	s.joins.mu.Lock()
	defer s.joins.mu.Unlock()
	if v.scope != s.currentScope() {
		return
	}
	m := s.joins.requester
	if approver {
		m = s.joins.approver
	}
	m[id] = v
}

func (s *Service) JoinStatus(ctx context.Context, id string) (JoinRequest, error) {
	remote := s.cfg.JoinRemote
	err := s.joinRemote()
	if err != nil {
		return JoinRequest{}, err
	}
	req, err := remote.Get(ctx, id)
	if err != nil {
		return JoinRequest{}, err
	}
	if req.ID != id {
		return JoinRequest{}, ErrJoin
	}
	own, ok := s.ownJoin(id, false)
	if !ok {
		return JoinRequest{}, fmt.Errorf("%w: request is not owned by this daemon", ErrJoin)
	}
	if own.payload != req.Payload {
		return JoinRequest{}, fmt.Errorf("%w: requester payload changed", ErrJoin)
	}
	req.Code = own.code
	return req, nil
}

func (s *Service) BeginJoin(ctx context.Context, id string) (string, error) {
	remote := s.cfg.JoinRemote
	err := s.joinRemote()
	if err != nil {
		return "", err
	}
	if err = s.requireActiveMember(ctx); err != nil {
		return "", err
	}
	req, err := remote.Get(ctx, id)
	if err != nil {
		return "", err
	}
	if err = liveJoin(req); err != nil {
		return "", err
	}
	payload, err := core.DecodeJoinPayload(req.Payload)
	if err != nil || payload.RequestID != id {
		return "", ErrJoin
	}
	if payload.DeviceKind == core.DeviceKindHostedService {
		return "", fmt.Errorf("%w: hosted-service join requests do not use comparison codes", ErrJoin)
	}
	own, ok := s.ownJoin(id, true)
	if !ok {
		nonce := make([]byte, core.NonceSize)
		if _, err = rand.Read(nonce); err != nil {
			return "", err
		}
		own = joinExchange{payload: req.Payload, nonce: nonce, scope: s.currentScope(), expires: req.ExpiresAt}
		commit, _ := core.Commit(nonce)
		req, err = remote.Respond(ctx, id, JoinStep{Kind: "commit", Value: commit[:], SigningPub: s.cfg.IdentityKey[ed25519.SeedSize:]})
		if err != nil {
			return "", err
		}
		s.saveJoin(id, own, true)
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		if err = checkApproverRequest(req, own, s.cfg.IdentityKey[ed25519.SeedSize:]); err != nil {
			return "", err
		}
		if len(req.RequesterNonce) == core.NonceSize {
			break
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-ticker.C:
		}
		req, err = remote.Get(ctx, id)
		if err != nil {
			return "", err
		}
	}
	own.requesterNonce = bytes.Clone(req.RequesterNonce)
	if len(req.ApproverNonce) == 0 {
		req, err = remote.Respond(ctx, id, JoinStep{Kind: "approver", Value: own.nonce})
	}
	if err != nil {
		return "", err
	}
	if err = checkApproverRequest(req, own, s.cfg.IdentityKey[ed25519.SeedSize:]); err != nil {
		return "", err
	}
	if !bytes.Equal(req.RequesterNonce, own.requesterNonce) || !bytes.Equal(req.ApproverNonce, own.nonce) {
		return "", ErrJoin
	}
	own.code, err = core.SAS(id, req.ApproverSigningPub, payload.SigningPub, payload.SealingPub, own.nonce, req.RequesterNonce)
	if err != nil {
		return "", err
	}
	s.saveJoin(id, own, true)
	return own.code, nil
}
func checkApproverRequest(req JoinRequest, own joinExchange, pub []byte) error {
	if err := liveJoin(req); err != nil {
		return err
	}
	if req.Payload != own.payload || !bytes.Equal(req.ApproverSigningPub, pub) || !core.VerifyCommit(req.Commit, own.nonce) {
		return ErrJoin
	}
	return nil
}

func (s *Service) ConfirmJoin(ctx context.Context, id, scanned string) error {
	remote := s.cfg.JoinRemote
	if err := s.joinRemote(); err != nil {
		return err
	}
	scope := s.currentScope()
	req, err := remote.Get(ctx, id)
	if err != nil {
		return err
	}
	if err = liveJoin(req); err != nil {
		return err
	}
	if req.ID != id {
		return ErrJoin
	}
	p, err := core.DecodeJoinPayload(req.Payload)
	if err != nil || p.RequestID != id {
		return ErrJoin
	}
	if err = s.verifyConfirmJoin(id, scanned, req, p); err != nil {
		return err
	}
	if req.IsOtherUser {
		return s.confirmOwnerApprovalJoin(ctx, remote, id, req)
	}
	return s.admitOwnJoin(ctx, req, p, scope, false)
}

// admitOwnJoin signs the verified requester onto this account's roster and
// completes its request. Callers have already verified the requester payload.
// Another device may have added the same one first, which is as good.
func (s *Service) admitOwnJoin(ctx context.Context, req JoinRequest, p core.JoinPayload, scope Scope, isLetInBySignIn bool) error {
	deviceID, err := core.DeviceID(p.SigningPub)
	if err != nil {
		return err
	}
	if err := s.addOwnDevice(ctx, deviceID, req, p, scope); err != nil && !s.isActiveDevice(deviceID) {
		return err
	}
	_, err = s.cfg.JoinRemote.Complete(ctx, req.ID, isLetInBySignIn)
	return err
}

func (s *Service) isActiveDevice(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.roster == nil || s.rosterScope != s.currentScope() {
		return false
	}
	_, isActive := s.roster.Active(id)
	return isActive
}

func (s *Service) addOwnDevice(ctx context.Context, deviceID string, req JoinRequest, p core.JoinPayload, scope Scope) error {
	if s.isActiveDevice(deviceID) {
		return nil
	}
	var err error
	cloudID := req.DaemonID
	if p.DeviceKind == core.DeviceKindBrowser {
		cloudID, err = s.registerJoinBrowser(ctx, p, scope)
		if err != nil {
			return err
		}
	}
	return s.sign(ctx, addEntry(core.Device{ID: deviceID, Kind: p.DeviceKind, SigningPub: p.SigningPub, SealingPub: p.SealingPub, Label: p.Label, CloudID: cloudID}), scope)
}

func (s *Service) verifyConfirmJoin(id, scanned string, req JoinRequest, p core.JoinPayload) error {
	if scanned != "" {
		if scanned != req.Payload {
			return fmt.Errorf("%w: scanned payload differs from request", ErrJoin)
		}
		return nil
	}
	if p.DeviceKind == core.DeviceKindHostedService {
		return fmt.Errorf("%w: hosted-service join requests require a scanned payload", ErrJoin)
	}
	own, ok := s.ownJoin(id, true)
	if !ok || own.code == "" {
		return fmt.Errorf("%w: compare codes before confirming", ErrJoin)
	}
	if err := checkApproverRequest(req, own, s.cfg.IdentityKey[ed25519.SeedSize:]); err != nil {
		return err
	}
	if !bytes.Equal(req.RequesterNonce, own.requesterNonce) || !bytes.Equal(req.ApproverNonce, own.nonce) {
		return ErrJoin
	}
	code, err := core.SAS(id, req.ApproverSigningPub, p.SigningPub, p.SealingPub, req.ApproverNonce, req.RequesterNonce)
	if err != nil || code != own.code {
		return ErrJoin
	}
	return nil
}

func (s *Service) confirmOwnerApprovalJoin(ctx context.Context, remote JoinRemote, id string, req JoinRequest) error {
	if req.OrganizationID == "" || req.RequesterUserID == "" || len(req.RequesterNonce) != core.NonceSize || len(req.ApproverNonce) != core.NonceSize {
		return fmt.Errorf("%w: owner approval requires organization, requester user, and revealed nonces", ErrJoin)
	}
	sig, err := core.SignOwnerApproval(core.OwnerApproval{
		OrganizationID:   req.OrganizationID,
		RequesterUserID:  req.RequesterUserID,
		RequestID:        id,
		RequesterPayload: []byte(req.Payload),
		RequesterNonce:   req.RequesterNonce,
		ApproverNonce:    req.ApproverNonce,
		ApproverDeviceID: s.id,
	}, s.cfg.IdentityKey)
	if err != nil {
		return err
	}
	_, err = remote.Respond(ctx, id, JoinStep{
		Kind:     "owner_approval",
		Value:    sig,
		DeviceID: s.id,
	})
	return err
}

// DenyJoin cancels a live join request (own or organization member's).
func (s *Service) DenyJoin(ctx context.Context, id string) error {
	remote := s.cfg.JoinRemote
	if err := s.joinRemote(); err != nil {
		return err
	}
	if id == "" {
		return ErrJoin
	}
	_, err := remote.Respond(ctx, id, JoinStep{Kind: "deny"})
	return err
}
