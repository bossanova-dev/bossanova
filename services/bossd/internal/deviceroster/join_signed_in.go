package deviceroster

import (
	"context"
	"fmt"
	"time"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
)

// letInWait is how long a request that a computer can let in by itself stays out
// of the list a person answers. The web app waits as long before it asks.
const letInWait = 15 * time.Second

// processJoins handles the waiting requests that need nobody at this computer.
func (s *Service) processJoins(ctx context.Context) {
	if s.cfg.JoinRemote == nil {
		return
	}
	joins, err := s.cfg.JoinRemote.List(ctx)
	if err != nil {
		s.cfg.Logger.Warn().Err(err).Msg("could not read which devices wait to join; trying again at the next sync")
		return
	}
	s.processOwnerApprovedJoins(ctx, joins)
	s.letInSignedInDevices(ctx, joins)
}

// newestPolicy chooses between the policy this computer holds and the one the
// cloud sent, and says whether new devices are let in under it. The held one is
// never replaced by an older one, or dropped because the cloud sends none, so
// the cloud cannot undo a person turning it off.
func (s *Service) newestPolicy(roster *core.Roster, sent *core.SignedNewDevicePolicy) (*core.SignedNewDevicePolicy, bool) {
	held := s.snapshot.NewDevicePolicy
	if sent != nil && (held == nil || sent.Revision > held.Revision) {
		sent.UserScope = s.scope.UserID
		if _, err := roster.LetsNewDevicesIn(sent); err != nil {
			s.cfg.Logger.Warn().Err(err).Msg("refused a change to whether new devices are let in; letting none in")
			return held, false
		}
		held = sent
	}
	letsIn, err := roster.LetsNewDevicesIn(held)
	if err != nil {
		s.cfg.Logger.Warn().Err(err).Msg("cannot check whether new devices are let in; letting none in")
	}
	return held, letsIn
}

func (s *Service) setLetsIn(letsIn bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.letsIn = letsIn
}

func (s *Service) letsNewDevicesIn() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.letsIn
}

// beingLetIn picks the requests a computer is probably letting in right now, so
// that no app asks a person about them for the few seconds that takes.
func (s *Service) beingLetIn(joins []JoinRequest) map[string]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	listed := map[string]time.Time{}
	waiting := map[string]bool{}
	for _, req := range joins {
		if !s.letsIn || !req.IsSignedIn || req.IsOtherUser || req.State != "pending" || req.RequesterDeviceKind == string(core.DeviceKindHostedService) {
			continue
		}
		first, ok := s.firstListed[req.ID]
		if !ok {
			first = time.Now()
		}
		listed[req.ID] = first
		waiting[req.ID] = time.Since(first) < letInWait
	}
	s.firstListed = listed
	return waiting
}

// letInSignedInDevices adds each device its owner signed in on, unless they
// turned that off. The policy is read again first.
func (s *Service) letInSignedInDevices(ctx context.Context, joins []JoinRequest) {
	var signedIn []JoinRequest
	for _, req := range joins {
		if req.IsSignedIn && !req.IsOtherUser && req.State == "pending" && liveJoin(req) == nil && !s.isOwnJoin(req) {
			signedIn = append(signedIn, req)
		}
	}
	if len(signedIn) == 0 {
		return
	}
	scope := s.currentScope()
	if err := s.requireActiveMember(ctx); err != nil || !s.letsNewDevicesIn() {
		return
	}
	for _, req := range signedIn {
		logger := s.cfg.Logger.With().Str("join_request_id", req.ID).Logger()
		if err := s.letIn(ctx, req, scope); err != nil {
			logger.Warn().Err(err).Msg("could not let in a device its owner signed in on")
			continue
		}
		logger.Info().Msg("let in a device its owner signed in on")
	}
}

func (s *Service) letIn(ctx context.Context, req JoinRequest, scope Scope) error {
	if req.RequesterUserID != scope.UserID {
		return fmt.Errorf("%w: requester user mismatch", ErrJoin)
	}
	p, err := core.DecodeJoinPayload(req.Payload)
	if err != nil || p.RequestID != req.ID {
		return ErrJoin
	}
	if !p.DeviceKind.CanSign() {
		return fmt.Errorf("%w: a %s needs its owner's approval", ErrJoin, p.DeviceKind)
	}
	return s.admitOwnJoin(ctx, req, p, scope, true)
}
