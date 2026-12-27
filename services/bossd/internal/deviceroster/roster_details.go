package deviceroster

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"time"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
)

type DeviceDetails struct {
	Device             core.Device
	AddedAt, RevokedAt time.Time
}
type RosterDetails struct {
	Devices []DeviceDetails
	OwnID   string
	// OwnFingerprint comes from the keys this daemon holds; a roster row could be anyone's.
	OwnFingerprint    string
	Status            Status
	HasRecoveryKey    bool
	RecoveryPublicKey []byte
	ApprovalWait      ApprovalWait
}

func (s *Service) Devices(ctx context.Context) (RosterDetails, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if err := s.syncLocked(ctx); err != nil {
		return RosterDetails{}, err
	}
	out := s.details()
	out.ApprovalWait = s.ApprovalWait()
	fingerprint, err := s.ownFingerprint(out.Devices)
	if err != nil {
		s.cfg.Logger.Warn().Err(err).Msg("computing this daemon's own fingerprint failed; the device list shows none")
	}
	out.OwnFingerprint = fingerprint
	return out, nil
}

// ownFingerprint is the fingerprint another device shows for this daemon while
// the roster is genuine. The roster decides only whether the sealing key
// counts, because an entry from before sealing keys has none. Both keys are
// this daemon's own, so no served row can put another device's value here.
func (s *Service) ownFingerprint(devices []DeviceDetails) (string, error) {
	signing := s.cfg.IdentityKey[ed25519.SeedSize:]
	for _, d := range devices {
		if d.Device.ID == s.id && len(d.Device.SealingPub) == 0 {
			return core.Fingerprint(signing, nil)
		}
	}
	sealing, err := s.sealingPublicKey()
	if err != nil {
		return "", fmt.Errorf("resolve sealing key: %w", err)
	}
	return core.Fingerprint(signing, sealing)
}

func (s *Service) details() RosterDetails {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := RosterDetails{OwnID: s.id, Status: s.status}
	if s.roster == nil {
		return out
	}
	out.RecoveryPublicKey = s.roster.RecoveryKey()
	out.HasRecoveryKey = len(out.RecoveryPublicKey) > 0
	for _, d := range s.roster.Devices() {
		v := DeviceDetails{Device: d}
		if d.AddedSeq < uint64(len(s.snapshot.Entries)) {
			v.AddedAt = s.snapshot.Entries[d.AddedSeq].CreatedAt
		}
		if d.RevokedSeq != nil && *d.RevokedSeq < uint64(len(s.snapshot.Entries)) {
			v.RevokedAt = s.snapshot.Entries[*d.RevokedSeq].CreatedAt
		}
		out.Devices = append(out.Devices, v)
	}
	return out
}
