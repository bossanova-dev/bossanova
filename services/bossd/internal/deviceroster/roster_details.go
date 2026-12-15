package deviceroster

import (
	"context"
	"time"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
)

type DeviceDetails struct {
	Device             core.Device
	AddedAt, RevokedAt time.Time
}
type RosterDetails struct {
	Devices           []DeviceDetails
	OwnID             string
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
	return out, nil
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
