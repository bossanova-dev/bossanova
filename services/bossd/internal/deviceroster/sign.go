package deviceroster

import (
	"context"
	"errors"
	"time"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
)

func (s *Service) SignAdd(ctx context.Context, subject core.Device) error {
	return s.sign(ctx, addEntry(subject), s.currentScope())
}

func addEntry(subject core.Device) core.Entry {
	return core.Entry{Kind: core.KindAdd, DeviceID: subject.ID, DeviceKind: subject.Kind, Label: subject.Label, SigningPub: subject.SigningPub, SealingPub: subject.SealingPub, CloudID: subject.CloudID}
}

func (s *Service) SignRevoke(ctx context.Context, id string) error {
	return s.sign(ctx, core.Entry{Kind: core.KindRevoke, DeviceID: id}, s.currentScope())
}

func (s *Service) sign(ctx context.Context, entry core.Entry, expectedScope Scope) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if err := s.syncLocked(ctx); err != nil {
		return err
	}
	for attempt := 0; attempt < 2; attempt++ {
		if s.scope != expectedScope || s.currentScope() != expectedScope {
			return core.ErrWrongUserScope
		}
		s.mu.RLock()
		roster := s.roster
		s.mu.RUnlock()
		if roster == nil {
			return ErrNotMember
		}
		if _, ok := roster.Active(s.id); !ok {
			return ErrNotMember
		}
		err := s.appendLocked(ctx, entry, roster.Head())
		if errors.Is(err, ErrHeadMismatch) && attempt == 0 {
			if err := s.syncLocked(ctx); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		return s.syncLocked(ctx)
	}
	return ErrHeadMismatch
}

func (s *Service) appendLocked(ctx context.Context, entry core.Entry, head core.Head) error {
	entry.UserScope = s.scope.UserID
	entry.Seq = head.Seq + 1
	entry.PrevHash = head.Hash[:]
	entry.Signer = s.id
	entry.CreatedAt = uint64(time.Now().Unix())
	rec, err := core.Sign(entry, s.cfg.IdentityKey)
	if err != nil {
		return err
	}
	if _, err := core.Verify(s.scope.UserID, append(snapshotRecords(s.snapshot), rec), &head); err != nil {
		return err
	}
	return s.cfg.Remote.Append(ctx, rec, &head)
}
