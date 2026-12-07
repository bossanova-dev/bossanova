package deviceroster

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"fmt"
	"time"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
)

func (s *Service) SetRecoveryKey(ctx context.Context, publicKey ed25519.PublicKey) error {
	return s.sign(ctx, core.Entry{Kind: core.KindSetRecovery, RecoveryPub: bytes.Clone(publicKey)}, s.currentScope())
}

func (s *Service) PrepareRecoveryAdd(ctx context.Context, label string) ([]byte, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	scope := s.currentScope()
	if err := s.syncLocked(ctx); err != nil {
		return nil, err
	}
	if s.scope != scope || s.currentScope() != scope {
		return nil, core.ErrWrongUserScope
	}
	s.mu.RLock()
	roster := s.roster
	s.mu.RUnlock()
	if roster == nil || len(roster.RecoveryKey()) == 0 {
		return nil, core.ErrNoRecoveryKey
	}
	head := roster.Head()
	entry := s.recoveryEntry(label)
	entry.UserScope, entry.Seq, entry.PrevHash = scope.UserID, head.Seq+1, head.Hash[:]
	entry.CreatedAt = uint64(time.Now().Unix())
	for _, d := range roster.Devices() {
		if d.ID == s.id {
			return nil, core.ErrDuplicateDevice
		}
	}
	return core.Encode(entry)
}

func (s *Service) recoveryEntry(label string) core.Entry {
	return core.Entry{Kind: core.KindAdd, DeviceID: s.id, DeviceKind: core.DeviceKindDaemon, Label: label, SigningPub: ed25519.PublicKey(s.cfg.IdentityKey[ed25519.SeedSize:]), CloudID: s.cfg.DaemonID, Signer: core.RecoverySigner}
}

func (s *Service) SubmitRecoveryAdd(ctx context.Context, record core.Record) error {
	entry, err := core.Decode(record.Entry)
	if err != nil {
		return err
	}
	own := s.recoveryEntry(entry.Label)
	if entry.Kind != own.Kind || entry.Signer != own.Signer || entry.DeviceID != own.DeviceID || entry.DeviceKind != own.DeviceKind || !bytes.Equal(entry.SigningPub, own.SigningPub) || entry.CloudID != own.CloudID || len(entry.SealingPub) != 0 {
		return fmt.Errorf("%w: recovery must add this daemon", core.ErrInvalidEntry)
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	scope := s.currentScope()
	if err := s.syncLocked(ctx); err != nil {
		return err
	}
	if s.scope != scope || s.currentScope() != scope {
		return core.ErrWrongUserScope
	}
	head := snapshotHead(s.snapshot)
	if head == nil {
		return core.ErrNoRecoveryKey
	}
	if _, _, err := core.CheckNext(scope.UserID, head, record); err != nil {
		return err
	}
	if _, err := core.Verify(scope.UserID, append(snapshotRecords(s.snapshot), record), head); err != nil {
		return err
	}
	if err := s.cfg.Remote.Append(ctx, record, head); err != nil {
		return err
	}
	return s.syncLocked(ctx)
}
