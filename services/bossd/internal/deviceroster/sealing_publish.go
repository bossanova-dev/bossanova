package deviceroster

import (
	"bytes"
	"context"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
)

// publishSealingKeyLocked records this daemon's sealing key on the roster when
// its own entry has none, as daemons enrolled before entries carried sealing
// keys do. Without it the daemon can neither mint nor receive content keys.
//
// Bosso verifies every append with the shared roster contract, so a bosso that
// does not know set_sealing refuses the entry and the roster stays readable by
// every client; the next sync retries.
func (s *Service) publishSealingKeyLocked(ctx context.Context) error {
	if s.Status().State != Member {
		return nil
	}
	sealing, err := s.sealingPublicKey()
	if err != nil {
		return err
	}
	if len(sealing) != core.SealingKeySize {
		return nil
	}
	return s.appendUnlessPresentLocked(ctx, s.scope, func(roster *core.Roster) (core.Entry, bool) {
		own, _ := roster.Active(s.id)
		if len(own.SealingPub) != 0 {
			return core.Entry{}, false
		}
		return core.Entry{Kind: core.KindSetSealing, DeviceID: s.id, SealingPub: bytes.Clone(sealing)}, true
	})
}
