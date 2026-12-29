package deviceroster

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"time"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossd/internal/domain"
)

func (s *Service) load(ctx context.Context) error {
	scope := s.currentScope()
	if scope.UserID == "" || scope.AccountScope == "" {
		return ErrNoOwner
	}
	if scope != s.scope {
		if s.scope.UserID != "" {
			s.Invalidate()
		}
		s.snapshot = domain.DeviceRosterSnapshot{}
		s.loaded = false
		s.scope = scope
		if s.cfg.StoreForScope != nil {
			s.cfg.Store = s.cfg.StoreForScope(scope.AccountScope)
		}
	}
	if s.cfg.Store == nil {
		return errors.New("roster store unavailable")
	}
	if s.loaded {
		return nil
	}
	snapshot, err := s.cfg.Store.Get(ctx)
	if err != nil {
		return err
	}
	if snapshot.Head != nil {
		roster, err := core.Verify(s.scope.UserID, snapshotRecords(snapshot), snapshotHead(snapshot))
		if err != nil {
			return fmt.Errorf("stored roster: %w", err)
		}
		if roster.Head() != *snapshotHead(snapshot) {
			return errors.New("stored roster head mismatch")
		}
		s.publish(roster)
	} else if len(snapshot.Entries) != 0 {
		return errors.New("stored roster entries have no pinned head")
	}
	s.snapshot = snapshot
	s.loaded = true
	return nil
}

func (s *Service) syncLocked(ctx context.Context) error {
	if err := s.load(ctx); err != nil {
		return s.failure(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		listing, err := s.cfg.Remote.List(ctx, uint64(len(s.snapshot.Entries)))
		if err != nil {
			return s.failure(err)
		}
		records, head := listing.Records, listing.Head
		if head == nil && len(s.snapshot.Entries) == 0 && len(records) == 0 {
			if attempt != 0 {
				return s.failure(errors.New("roster remained empty after genesis"))
			}
			if err := s.genesis(ctx); err != nil && !errors.Is(err, ErrHeadMismatch) {
				return s.failure(err)
			}
			continue
		}
		if head == nil {
			return s.failure(core.ErrRollback)
		}
		all := append(snapshotRecords(s.snapshot), records...)
		roster, err := core.Verify(s.scope.UserID, all, snapshotHead(s.snapshot))
		if err != nil {
			return s.failure(err)
		}
		if roster.Head() != *head {
			return s.failure(errors.New("remote roster head does not match verified chain"))
		}
		// Persist only the trusted prefix: a pin at or past a pending reset
		// would trust it on the next sync without a person deciding to.
		trusted := roster.TrustedHead()
		snapshot, err := makeSnapshot(all[:trusted.Seq+1], trusted)
		if err != nil {
			return s.failure(err)
		}
		policy, letsIn := s.newestPolicy(roster, listing.NewDevicePolicy)
		snapshot.NewDevicePolicy = policy
		if err := s.cfg.Store.Set(ctx, snapshot); err != nil {
			return s.failure(err)
		}
		s.snapshot = snapshot
		s.publish(roster)
		s.setLetsIn(letsIn)
		return nil
	}
	return s.failure(errors.New("roster genesis could not be synchronized"))
}

func (s *Service) genesis(ctx context.Context) error {
	sealingPublic, err := s.sealingPublicKey()
	if err != nil {
		return err
	}
	rec, err := core.Sign(core.Entry{UserScope: s.scope.UserID, Kind: core.KindGenesis, DeviceID: s.id, DeviceKind: core.DeviceKindDaemon, SigningPub: ed25519.PublicKey(s.cfg.IdentityKey[ed25519.SeedSize:]), SealingPub: sealingPublic, CloudID: s.cfg.DaemonID, Signer: s.id, CreatedAt: uint64(time.Now().Unix())}, s.cfg.IdentityKey)
	if err != nil {
		return err
	}
	return s.cfg.Remote.Append(ctx, rec, nil)
}

func makeSnapshot(records []core.Record, head core.Head) (domain.DeviceRosterSnapshot, error) {
	now := time.Now().UTC()
	snapshot := domain.DeviceRosterSnapshot{Head: &domain.DeviceRosterHead{Seq: head.Seq, EntryHash: head.Hash, VerifiedAt: now}}
	for _, rec := range records {
		e, err := core.Decode(rec.Entry)
		if err != nil {
			return domain.DeviceRosterSnapshot{}, err
		}
		snapshot.Entries = append(snapshot.Entries, domain.DeviceRosterEntry{Seq: e.Seq, Entry: rec.Entry, Signature: rec.Signature, EntryHash: core.EntryHash(rec.Entry), CreatedAt: time.Unix(int64(e.CreatedAt), 0).UTC()})
	}
	return snapshot, nil
}

func (s *Service) publish(roster *core.Roster) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.ResolveScope != nil && s.cfg.ResolveScope() != s.scope {
		return
	}
	changed := s.roster == nil || s.roster.Head() != roster.Head() || s.rosterScope != s.scope
	previouslyRevoked := make(map[string]bool)
	if s.roster != nil {
		for _, device := range s.roster.Devices() {
			previouslyRevoked[device.ID] = !device.Active
		}
	}
	for _, device := range roster.Devices() {
		if !device.Active && !previouslyRevoked[device.ID] {
			s.revokeSubscribers(device.ID)
			s.revokeSubscribers(device.CloudID)
		}
	}
	s.roster = roster
	s.rosterScope = s.scope
	s.status = Status{State: NotMember, Head: roster.Head(), HasHead: true}
	if _, ok := roster.Active(s.id); ok {
		s.status.State = Member
	}
	if reset, ok := roster.PendingReset(); ok {
		s.status = Status{State: ResetPending, Head: roster.TrustedHead(), HasHead: true, PendingReset: &reset, Reason: resetPendingReason(reset)}
	}
	if changed && s.cfg.OnChange != nil {
		s.cfg.OnChange()
	}
}

func (s *Service) revokeSubscribers(id string) {
	for ch := range s.subscribers[id] {
		close(ch)
	}
	delete(s.subscribers, id)
}
