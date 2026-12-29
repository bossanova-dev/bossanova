package deviceroster

import (
	"context"
	"errors"
	"strings"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
)

var (
	// ErrNoPendingReset means the roster carries no reset to trust.
	ErrNoPendingReset = errors.New("device roster has no pending reset")
	// ErrResetFingerprintMismatch means the typed fingerprint is not the
	// pending reset device's fingerprint.
	ErrResetFingerprintMismatch = errors.New("fingerprint does not match the device that reset this account")
)

func resetPendingReason(reset core.Reset) string {
	return core.ResetNotice(reset.CreatedTime(), reset.DeviceKind, reset.Fingerprint)
}

// TrustReset re-pins the roster at its pending reset once a person has
// compared the new device's fingerprint. This daemon was revoked by the
// reset and stays revoked: the roster never re-adds a known device id
// (BOS-3025 tracks a fresh identity). Content keys held under the previous
// epoch are dropped.
func (s *Service) TrustReset(ctx context.Context, fingerprint string) (core.Reset, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if err := s.load(ctx); err != nil {
		return core.Reset{}, err
	}
	listing, err := s.cfg.Remote.List(ctx, uint64(len(s.snapshot.Entries)))
	if err != nil {
		return core.Reset{}, err
	}
	records, head := listing.Records, listing.Head
	if head == nil {
		return core.Reset{}, core.ErrRollback
	}
	all := append(snapshotRecords(s.snapshot), records...)
	roster, err := core.Verify(s.scope.UserID, all, snapshotHead(s.snapshot))
	if err != nil {
		return core.Reset{}, err
	}
	if roster.Head() != *head {
		return core.Reset{}, errors.New("remote roster head does not match verified chain")
	}
	reset, ok := roster.PendingReset()
	if !ok {
		return core.Reset{}, ErrNoPendingReset
	}
	if !strings.EqualFold(strings.TrimSpace(fingerprint), reset.Fingerprint) {
		return core.Reset{}, ErrResetFingerprintMismatch
	}
	pin := reset.Head()
	trusted, err := core.Verify(s.scope.UserID, all, &pin)
	if err != nil {
		return core.Reset{}, err
	}
	trustedHead := trusted.TrustedHead()
	snapshot, err := makeSnapshot(all[:trustedHead.Seq+1], trustedHead)
	if err != nil {
		return core.Reset{}, err
	}
	snapshot.NewDevicePolicy = s.snapshot.NewDevicePolicy
	if err := s.cfg.Store.Set(ctx, snapshot); err != nil {
		return core.Reset{}, err
	}
	s.snapshot = snapshot
	s.publish(trusted)
	if s.cfg.OnResetTrusted != nil {
		s.cfg.OnResetTrusted()
	}
	reset.Pending = false
	return reset, nil
}
