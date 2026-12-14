package upstream

import (
	"context"
	"errors"
	"sync"
	"time"

	org "github.com/recurser/bossalib/contract/cloud/orgroster"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/rs/zerolog/log"
)

func (c *StreamClient) startOrganizationRefresh(ctx context.Context) <-chan struct{} {
	if c.organizationRoster == nil {
		done := make(chan struct{})
		close(done)
		return done
	}
	release := c.organizationRoster.registerRefreshRunner()
	if err := c.organizationRoster.requestRefresh(); err != nil {
		c.logger.Warn().Err(err).Msg("organization roster refresh unavailable")
	}
	return safego.Go(c.logger, func() {
		defer release()
		c.organizationRoster.runRefreshes(ctx)
	})
}

// registerRefreshRunner records a refresh loop that will run requested epochs.
// Its release settles an epoch no remaining loop will run, failing closed.
func (s *OrganizationRosterSync) registerRefreshRunner() func() {
	s.mu.Lock()
	s.runners++
	s.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.runners--
			if s.runners == 0 {
				s.abandonRefreshLocked()
			}
		})
	}
}

func (s *OrganizationRosterSync) invalidateOrganizations() (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.invalidateOrganizationsLocked()
}

func (s *OrganizationRosterSync) invalidateOrganizationsLocked() (uint64, error) {
	if _, err := s.currentScope(); err != nil {
		return 0, err
	}
	s.holdActiveSubscribersLocked()
	s.refreshOwed = true
	s.listed = false
	s.listedOrgs = nil
	s.epoch++
	clear(s.generations)
	clear(s.verified)
	clear(s.pendingOrgs)
	return s.epoch, nil
}

// invalidateOrganization starts a sync of one organization. A single-org sync
// (nil epoch) owns the subscribers it holds until endSync.
func (s *OrganizationRosterSync) invalidateOrganization(id string, epoch *uint64) (deviceroster.Scope, uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	scope, err := s.currentScope()
	if err != nil {
		return scope, 0, err
	}
	if epoch != nil && *epoch != s.epoch {
		return scope, 0, errors.New("organization roster refresh superseded")
	}
	if epoch == nil {
		s.syncing++
	}
	before := s.snapshotSubscribersLocked(scope.UserID)
	invalidated, hadOrg := s.verified[id]
	s.revision++
	s.generations[id] = s.revision
	delete(s.verified, id)
	// Only an org that already counted toward teammate roles narrows them while
	// it syncs; an unlisted org a join request names cannot.
	_, listedOrg := s.listedOrgs[id]
	if id != "" && (hadOrg || listedOrg) {
		if s.pendingOrgs == nil {
			s.pendingOrgs = make(map[string]struct{})
		}
		s.pendingOrgs[id] = struct{}{}
	}
	// The sync re-verifies this org, so its teammates stay held until it settles.
	if hadOrg && invalidated.roster != nil {
		for subID, prev := range before {
			if subscriberAffectedByOrg(invalidated.roster, scope.UserID, prev.users) {
				s.holdSubscriberLocked(subID, prev)
				delete(before, subID)
			}
		}
	}
	s.revokeChangedSubscribersLocked(scope.UserID, before)
	return scope, s.revision, nil
}

func (s *OrganizationRosterSync) refreshRequests() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.requests == nil {
		s.requests = make(chan struct{}, 1)
	}
	return s.requests
}

func (s *OrganizationRosterSync) recordEpochOrganizations(epoch uint64, ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	scope, err := s.currentScope()
	if err != nil {
		return err
	}
	if epoch != s.epoch {
		return errors.New("organization roster refresh superseded")
	}
	before := s.snapshotSubscribersLocked(scope.UserID)
	s.listed = true
	listed := make(map[string]struct{}, len(ids))
	s.listedOrgs = listed
	for _, id := range ids {
		listed[id] = struct{}{}
		if _, ok := s.verified[id]; ok {
			continue
		}
		if s.pendingOrgs == nil {
			s.pendingOrgs = make(map[string]struct{})
		}
		s.pendingOrgs[id] = struct{}{}
	}
	// A retried refresh reuses its epoch, so an org the listing no longer
	// names must stop narrowing teammate roles.
	for id := range s.pendingOrgs {
		if _, ok := listed[id]; !ok {
			delete(s.pendingOrgs, id)
		}
	}
	s.revokeChangedSubscribersLocked(scope.UserID, before)
	return nil
}

func (s *OrganizationRosterSync) organizationPending(id string, epoch uint64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.currentScope(); err != nil {
		return false, err
	}
	if epoch != s.epoch {
		return false, errors.New("organization roster refresh superseded")
	}
	_, verified := s.verified[id]
	return !verified, nil
}

func (s *OrganizationRosterSync) refreshPending(ctx context.Context) error {
	s.mu.Lock()
	_, err := s.currentScope()
	epoch := s.epoch
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return s.syncOrganizations(ctx, epoch)
}

func (s *OrganizationRosterSync) requestRefresh() error {
	s.refreshRequests()
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.invalidateOrganizationsLocked(); err != nil {
		return err
	}
	select {
	case s.requests <- struct{}{}:
	default:
	}
	if s.runners == 0 {
		s.abandonRefreshLocked()
	}
	return nil
}

// retryPendingOrganization asks the refresh loop to re-list and re-sync when a
// failed single-org sync left id pending, so its narrowing does not outlive the
// failure. The retry reuses the epoch and so holds no subscribers.
func (s *OrganizationRosterSync) retryPendingOrganization(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, pending := s.pendingOrgs[id]; !pending {
		return
	}
	if s.requests == nil {
		s.requests = make(chan struct{}, 1)
	}
	select {
	case s.requests <- struct{}{}:
	default:
	}
}

// abandonRefreshLocked settles an owed epoch refresh that no loop will run.
func (s *OrganizationRosterSync) abandonRefreshLocked() {
	if s.refreshOwed {
		s.refreshOwed = false
		s.settleIfIdleLocked()
	}
}

func (s *OrganizationRosterSync) runRefreshes(ctx context.Context) {
	requests := s.refreshRequests()
	var retry <-chan time.Time
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	delay := time.Second
	for {
		select {
		case <-ctx.Done():
			return
		case <-requests:
		case <-retry:
		}
		if err := s.refreshPending(ctx); err != nil {
			log.Warn().Err(err).Msg("organization roster refresh incomplete; retrying")
			if timer == nil {
				timer = time.NewTimer(delay)
			} else {
				timer.Reset(delay)
			}
			retry = timer.C
			delay = min(2*delay, 30*time.Second)
		} else {
			if timer != nil {
				timer.Stop()
			}
			retry = nil
			delay = time.Second
		}
	}
}

func (s *OrganizationRosterSync) publishOrganization(scope deviceroster.Scope, id string, revision uint64, verified verifiedOrganization) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scope != scope || s.Owner() != scope {
		return errors.New("organization roster account changed during sync")
	}
	before := s.snapshotSubscribersLocked(scope.UserID)
	// A newer notification invalidates authority even while this refresh is in flight.
	if pending, present := s.generations[id]; present && pending == revision {
		s.verified[id] = verified
		delete(s.pendingOrgs, id)
	}
	s.rememberPersistedRosterLocked(id, verified.roster)
	s.revokeChangedSubscribersLocked(scope.UserID, before)
	return nil
}

func (s *OrganizationRosterSync) rememberPersistedRosterLocked(id string, roster *org.Roster) {
	if id == "" || roster == nil {
		return
	}
	if s.persisted == nil {
		s.persisted = make(map[string]*org.Roster)
	}
	if cur := s.persisted[id]; cur == nil || roster.Head().Seq >= cur.Head().Seq {
		s.persisted[id] = roster
	}
}

// holdActiveSubscribersLocked records each teammate subscriber's current
// authorization before the verified organizations are cleared, so a refresh
// that re-verifies an unchanged roster keeps its terminals open.
func (s *OrganizationRosterSync) holdActiveSubscribersLocked() {
	for id, state := range s.snapshotSubscribersLocked(s.scope.UserID) {
		s.holdSubscriberLocked(id, state)
	}
}

// holdSubscriberLocked keeps the earliest authorization held for a subscriber
// and merges every later one, so settling can see any broader grant an attach
// opened while the hold was outstanding.
func (s *OrganizationRosterSync) holdSubscriberLocked(id string, state teammateSubscriptionState) {
	cur, ok := s.held[id]
	if !ok {
		if s.held == nil {
			s.held = make(map[string]heldSubscriber)
		}
		s.held[id] = heldSubscriber{first: state, broadest: state.role}
		return
	}
	if !sameTeammateDevice(cur.first, state) {
		cur.conflicted = true
	}
	if roleRank(state.role) > roleRank(cur.broadest) {
		cur.broadest = state.role
	}
	s.held[id] = cur
}

// syncOwnedLocked reports whether an owed or in-flight sync will settle the
// held subscribers.
func (s *OrganizationRosterSync) syncOwnedLocked() bool {
	return s.refreshOwed || s.syncing > 0
}

// settleIfIdleLocked settles the held subscribers once no sync owns them. An
// organization still pending then is one whose sync failed, so it narrows.
func (s *OrganizationRosterSync) settleIfIdleLocked() {
	if !s.syncOwnedLocked() {
		s.settleHeldLocked()
	}
}

func (s *OrganizationRosterSync) beginSync() {
	s.mu.Lock()
	s.syncing++
	s.mu.Unlock()
}

func (s *OrganizationRosterSync) endSync() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncing--
	s.settleIfIdleLocked()
}

// endRefresh ends an epoch refresh. A superseded epoch leaves the owed refresh
// to the epoch that replaced it.
func (s *OrganizationRosterSync) endRefresh(epoch uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncing--
	if epoch == s.epoch {
		s.refreshOwed = false
	}
	s.settleIfIdleLocked()
}

// settleHeldLocked revokes each held subscriber whose authorization changed or
// that may hold a grant broader than its settled one.
func (s *OrganizationRosterSync) settleHeldLocked() {
	for id, h := range s.held {
		after, ok := s.lookupTeammateLocked(s.scope.UserID, id)
		if !ok || h.conflicted || !sameTeammateAuthorization(h.first, after) || roleRank(h.broadest) > roleRank(after.role) {
			s.revokeSubscribersLocked(id)
		}
	}
	clear(s.held)
}

func (s *OrganizationRosterSync) revokeHeldSubscribersLocked() {
	for id := range s.held {
		s.revokeSubscribersLocked(id)
	}
	clear(s.held)
}

type heldSubscriber struct {
	first      teammateSubscriptionState
	broadest   org.Role
	conflicted bool
}

func roleRank(role org.Role) int {
	switch role {
	case org.RoleAdmin:
		return 2
	case org.RoleMember:
		return 1
	}
	return 0
}
