package deviceroster

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"os"
	"time"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
)

// ApprovalWaitState says why a daemon outside its user's roster is not yet a member.
type ApprovalWaitState string

const (
	// ApprovalWaiting: this daemon's join request is open (or being created).
	ApprovalWaiting ApprovalWaitState = "waiting"
	// ApprovalDeclined: a trusted device declined the request. The daemon does
	// not ask again by itself; an explicit request or a restart does.
	ApprovalDeclined ApprovalWaitState = "declined"
	// ApprovalRevoked: the roster revoked this identity, which can never be re-added.
	ApprovalRevoked ApprovalWaitState = "revoked"
)

// joinRetryAfter spaces automatic request attempts after a failed create.
const joinRetryAfter = time.Minute

// ApprovalWait is this daemon's own pending request to join its user's roster.
// The zero value means there is nothing to wait for.
type ApprovalWait struct {
	State     ApprovalWaitState
	RequestID string
	Code      string
	ExpiresAt time.Time
}

// Message is the one sentence the log, doctor and TUI show for this wait.
func (w ApprovalWait) Message() string {
	switch w.State {
	case ApprovalWaiting:
		if w.Code != "" {
			return "waiting for approval from another device, code " + w.Code
		}
		return "waiting for approval from another device; approve this machine in Devices on a device you already use"
	case ApprovalDeclined:
		return "another device declined this machine's request to join; run boss devices request to ask again"
	case ApprovalRevoked:
		return "this machine was removed from your trusted devices and cannot rejoin with its current identity"
	default:
		return ""
	}
}

// ApprovalWait derives the wait from the verified roster and the live exchange;
// it stores no state of its own.
func (s *Service) ApprovalWait() ApprovalWait {
	if s.cfg.JoinRemote == nil {
		return ApprovalWait{}
	}
	s.mu.RLock()
	state := s.status.State
	revoked := false
	if s.roster != nil {
		for _, d := range s.roster.Devices() {
			if d.ID == s.id && !d.Active {
				revoked = true
			}
		}
	}
	s.mu.RUnlock()
	if state != NotMember {
		return ApprovalWait{}
	}
	if revoked {
		return ApprovalWait{State: ApprovalRevoked}
	}
	s.joins.mu.Lock()
	defer s.joins.mu.Unlock()
	if s.joins.declined != "" {
		return ApprovalWait{State: ApprovalDeclined, RequestID: s.joins.declined}
	}
	if id, v, ok := s.liveRequesterLocked(); ok {
		return ApprovalWait{State: ApprovalWaiting, RequestID: id, Code: v.code, ExpiresAt: v.expires}
	}
	return ApprovalWait{State: ApprovalWaiting}
}

// liveRequesterLocked returns this daemon's newest unexpired request in the current scope.
func (s *Service) liveRequesterLocked() (string, joinExchange, bool) {
	s.pruneJoins()
	var (
		bestID string
		best   joinExchange
	)
	for id, v := range s.joins.requester {
		if bestID == "" || v.expires.After(best.expires) {
			bestID, best = id, v
		}
	}
	return bestID, best, bestID != ""
}

// wantsJoinRequest reports, without a network call, whether the daemon should
// open a request now: it is outside a verified roster that it may join, and
// it has no live, declined or recently failed request.
func (s *Service) wantsJoinRequest(now time.Time) bool {
	w := s.ApprovalWait()
	if w.State != ApprovalWaiting || w.RequestID != "" {
		return false
	}
	s.joins.mu.Lock()
	defer s.joins.mu.Unlock()
	return !now.Before(s.joins.nextAttempt)
}

// ensureJoinRequest opens this daemon's join request when it wants one. The
// relay keeps one live request per device, so a restart replaces the previous
// process's request rather than adding a second.
func (s *Service) ensureJoinRequest(ctx context.Context) {
	if !s.wantsJoinRequest(time.Now()) {
		return
	}
	req, err := s.requestJoin(ctx, s.joinLabel(), false)
	if err != nil {
		s.joins.mu.Lock()
		s.joins.nextAttempt = time.Now().Add(joinRetryAfter)
		s.joins.mu.Unlock()
		s.cfg.Logger.Warn().Err(err).Dur("retry_in", joinRetryAfter).Msg("could not request approval for this machine from your other devices")
		return
	}
	s.cfg.Logger.Info().Str("join_request_id", req.ID).Time("expires_at", req.ExpiresAt).Msg("requested approval for this machine from your other devices")
}

func (s *Service) joinLabel() string {
	if s.cfg.JoinLabel != "" {
		return s.cfg.JoinLabel
	}
	if host, err := os.Hostname(); err == nil && host != "" {
		return host
	}
	return "daemon"
}

// liveOwnJoin returns this daemon's open request as the relay now reports it,
// forgetting one the relay no longer holds open.
func (s *Service) liveOwnJoin(ctx context.Context) (JoinRequest, bool) {
	s.joins.mu.Lock()
	id, _, ok := s.liveRequesterLocked()
	s.joins.mu.Unlock()
	if !ok {
		return JoinRequest{}, false
	}
	req, err := s.JoinStatus(ctx, id)
	if err == nil && liveJoin(req) == nil {
		return req, true
	}
	if err == nil && req.State == "canceled" {
		s.declineJoin(id)
		return JoinRequest{}, false
	}
	s.forgetJoin(id)
	return JoinRequest{}, false
}

func (s *Service) declineJoin(id string) {
	s.joins.mu.Lock()
	defer s.joins.mu.Unlock()
	if _, ok := s.joins.requester[id]; ok {
		delete(s.joins.requester, id)
		s.joins.declined = id
	}
}

func (s *Service) forgetJoin(id string) {
	s.joins.mu.Lock()
	defer s.joins.mu.Unlock()
	delete(s.joins.requester, id)
}

// isOwnJoin reports whether a listed request was made by this daemon's identity.
func (s *Service) isOwnJoin(req JoinRequest) bool {
	p, err := core.DecodeJoinPayload(req.Payload)
	return err == nil && bytes.Equal(p.SigningPub, s.cfg.IdentityKey[ed25519.SeedSize:])
}

// logApprovalWait writes the wait's sentence to the log each time it changes,
// so a daemon outside the roster says why instead of reconnecting silently.
func (s *Service) logApprovalWait() {
	w := s.ApprovalWait()
	msg := w.Message()
	s.joins.mu.Lock()
	previous := s.joins.logged
	s.joins.logged = msg
	s.joins.mu.Unlock()
	switch {
	case msg == previous:
	case msg != "":
		s.cfg.Logger.Warn().Str("approval_state", string(w.State)).Str("join_request_id", w.RequestID).Msg(msg)
	case s.Status().State == Member:
		s.cfg.Logger.Info().Msg("this machine is approved and is now one of your trusted devices")
	}
}
