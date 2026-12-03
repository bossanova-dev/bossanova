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
func (s *Service) advanceJoin(ctx context.Context, id string) error {
	own, ok := s.ownJoin(id, false)
	if !ok {
		return nil
	}
	req, err := s.JoinStatus(ctx, id)
	if err != nil {
		return err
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
	if !trusted {
		return fmt.Errorf("%w: approver is not a verified roster device", ErrJoin)
	}
	if len(own.commit) == 0 {
		own.commit = bytes.Clone(req.Commit)
		own.approverPub = bytes.Clone(req.ApproverSigningPub)
	}
	if !bytes.Equal(own.commit, req.Commit) || !bytes.Equal(own.approverPub, req.ApproverSigningPub) {
		return ErrJoin
	}
	if len(own.nonce) == 0 {
		own.nonce = make([]byte, core.NonceSize)
		if _, err = rand.Read(own.nonce); err != nil {
			return err
		}
		s.saveJoin(id, own, false)
	}
	if len(req.RequesterNonce) == 0 {
		req, err = s.cfg.JoinRemote.Respond(ctx, id, JoinStep{Kind: "requester", Value: own.nonce})
		if err != nil {
			return err
		}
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
