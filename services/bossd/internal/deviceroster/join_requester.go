package deviceroster

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
)

func (s *Service) pollJoins(ctx context.Context) {
	s.joins.mu.Lock()
	s.pruneJoins()
	ids := make([]string, 0, len(s.joins.requester))
	for id := range s.joins.requester {
		ids = append(ids, id)
	}
	s.joins.mu.Unlock()
	for _, id := range ids {
		if err := s.advanceJoin(ctx, id); err != nil {
			s.cfg.Logger.Debug().Err(err).Msg("device join exchange pending")
		}
	}
}

func (s *Service) processOwnerApprovedJoins(ctx context.Context) {
	if s.cfg.JoinRemote == nil {
		return
	}
	joins, err := s.cfg.JoinRemote.List(ctx)
	if err != nil {
		return
	}
	for _, req := range joins {
		if req.IsOtherUser || req.State != "revealed" || len(req.OwnerApprovalSignature) == 0 {
			continue
		}
		if err := s.ProcessOwnerApprovedJoin(ctx, req); err != nil {
			s.cfg.Logger.Debug().Err(err).Str("join_request_id", req.ID).Msg("owner-approved join rejected")
		}
	}
}

// ProcessOwnerApprovedJoin verifies an organization admin's signed attestation
// on a revealed join request for this daemon's own user, appends the KindAdd
// entry signed by this daemon's key, and completes the request.
func (s *Service) ProcessOwnerApprovedJoin(ctx context.Context, req JoinRequest) error {
	remote := s.cfg.JoinRemote
	if err := s.joinRemote(); err != nil {
		return err
	}
	if err := liveJoin(req); err != nil {
		return err
	}
	if req.IsOtherUser || req.State != "revealed" {
		return fmt.Errorf("%w: request is not a revealed own-user join", ErrJoin)
	}
	if req.OrganizationID == "" || req.OwnerApproverUserID == "" || req.OwnerApproverDeviceID == "" || len(req.OwnerApprovalSignature) == 0 {
		return fmt.Errorf("%w: incomplete owner approval metadata", ErrJoin)
	}
	lookup := s.orgAdminSigningKey()
	if lookup == nil {
		return fmt.Errorf("%w: organization roster verifier unavailable", ErrJoin)
	}
	pub, err := lookup(ctx, req.OrganizationID, req.OwnerApproverUserID, req.OwnerApproverDeviceID)
	if err != nil {
		return fmt.Errorf("%w: verify organization admin device: %w", ErrJoin, err)
	}
	if !bytes.Equal(req.ApproverSigningPub, pub) || !core.VerifyCommit(req.Commit, req.ApproverNonce) {
		return fmt.Errorf("%w: approver handshake key or commit mismatch", ErrJoin)
	}
	scope := s.currentScope()
	if scope.UserID == "" {
		return fmt.Errorf("%w: local user scope unavailable", ErrJoin)
	}
	if req.RequesterUserID != "" && req.RequesterUserID != scope.UserID {
		return fmt.Errorf("%w: requester user mismatch", ErrJoin)
	}
	if err := core.VerifyOwnerApproval(core.OwnerApproval{
		OrganizationID:   req.OrganizationID,
		RequesterUserID:  scope.UserID,
		RequestID:        req.ID,
		RequesterPayload: []byte(req.Payload),
		RequesterNonce:   req.RequesterNonce,
		ApproverNonce:    req.ApproverNonce,
		ApproverDeviceID: req.OwnerApproverDeviceID,
	}, req.OwnerApprovalSignature, pub); err != nil {
		return fmt.Errorf("%w: %w", ErrJoin, err)
	}
	p, err := core.DecodeJoinPayload(req.Payload)
	if err != nil || p.RequestID != req.ID {
		return ErrJoin
	}
	deviceID, err := core.DeviceID(p.SigningPub)
	if err != nil {
		return err
	}
	cloudID := req.DaemonID
	if p.DeviceKind == core.DeviceKindBrowser {
		cloudID, err = s.registerJoinBrowser(ctx, p, scope)
		if err != nil {
			return err
		}
	}
	if err = s.sign(ctx, addEntry(core.Device{
		ID:         deviceID,
		Kind:       p.DeviceKind,
		SigningPub: p.SigningPub,
		SealingPub: p.SealingPub,
		Label:      p.Label,
		CloudID:    cloudID,
	}), scope); err != nil {
		return err
	}
	_, err = remote.Complete(ctx, req.ID)
	return err
}
func (s *Service) isTrustedApprover(ctx context.Context, req JoinRequest) bool {
	s.mu.RLock()
	trusted := false
	if s.roster != nil {
		for _, d := range s.roster.Devices() {
			if d.Active && bytes.Equal(d.SigningPub, req.ApproverSigningPub) {
				trusted = true
				break
			}
		}
	}
	s.mu.RUnlock()
	if trusted || req.OrganizationID == "" || req.OwnerApproverUserID == "" {
		return trusted
	}
	lookup := s.orgAdminSigningKey()
	if lookup == nil {
		return false
	}
	approverDevID, err := core.DeviceID(req.ApproverSigningPub)
	if err != nil {
		return false
	}
	pub, err := lookup(ctx, req.OrganizationID, req.OwnerApproverUserID, approverDevID)
	return err == nil && bytes.Equal(pub, req.ApproverSigningPub)
}

func (s *Service) revealRequesterNonce(ctx context.Context, id string, own *joinExchange, req JoinRequest) (JoinRequest, error) {
	if len(own.nonce) == 0 {
		own.nonce = make([]byte, core.NonceSize)
		if _, err := rand.Read(own.nonce); err != nil {
			return JoinRequest{}, err
		}
		s.saveJoin(id, *own, false)
	}
	if len(req.RequesterNonce) == 0 {
		return s.cfg.JoinRemote.Respond(ctx, id, JoinStep{Kind: "requester", Value: own.nonce})
	}
	return req, nil
}

func (s *Service) advanceJoin(ctx context.Context, id string) error {
	own, ok := s.ownJoin(id, false)
	if !ok {
		return nil
	}
	req, err := s.JoinStatus(ctx, id)
	if err != nil {
		return err
	}
	if req.State == "canceled" {
		s.declineJoin(id)
	}
	if err = liveJoin(req); err != nil {
		return err
	}
	if req.State == "completed" {
		return s.Sync(ctx)
	}
	if len(req.Commit) == 0 {
		return nil
	}
	if err = s.Sync(ctx); err != nil {
		return err
	}
	if !s.isTrustedApprover(ctx, req) {
		return fmt.Errorf("%w: approver is not a verified roster device", ErrJoin)
	}
	if len(own.commit) == 0 {
		own.commit = bytes.Clone(req.Commit)
		own.approverPub = bytes.Clone(req.ApproverSigningPub)
	}
	if !bytes.Equal(own.commit, req.Commit) || !bytes.Equal(own.approverPub, req.ApproverSigningPub) {
		return ErrJoin
	}
	req, err = s.revealRequesterNonce(ctx, id, &own, req)
	if err != nil {
		return err
	}
	if req.Payload != own.payload || !bytes.Equal(req.Commit, own.commit) || !bytes.Equal(req.ApproverSigningPub, own.approverPub) || !bytes.Equal(req.RequesterNonce, own.nonce) {
		return ErrJoin
	}
	if len(req.ApproverNonce) == 0 {
		return nil
	}
	if !core.VerifyCommit(req.Commit, req.ApproverNonce) {
		return ErrJoin
	}
	p, err := core.DecodeJoinPayload(own.payload)
	if err != nil {
		return err
	}
	own.code, err = core.SAS(id, req.ApproverSigningPub, p.SigningPub, p.SealingPub, req.ApproverNonce, own.nonce)
	if err != nil {
		return err
	}
	s.saveJoin(id, own, false)
	return nil
}
