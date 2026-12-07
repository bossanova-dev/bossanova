package main

import (
	"context"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossd/internal/credsync"
	"github.com/rs/zerolog/log"
)

type daemonCredentialRoster struct{ w *daemonWiring }

func (r daemonCredentialRoster) CredentialDevices() (map[string]core.Device, error) {
	if r.w.deviceRoster == nil {
		return nil, nil
	}
	return r.w.deviceRoster.CredentialDevices()
}

func (w *daemonWiring) rosterCarryOverDevices(ctx context.Context) ([]core.Device, error) {
	var result []core.Device
	if w.viewerApprovals != nil {
		approvals, err := w.viewerApprovals.List(ctx)
		if err != nil {
			return nil, err
		}
		for _, a := range approvals {
			var id string
			if len(a.SigningPublicKey) == 0 {
				id, err = core.LegacyDeviceID(a.PublicKey)
			} else {
				id, err = core.DeviceID(a.SigningPublicKey)
			}
			if err != nil {
				return nil, err
			}
			result = append(result, core.Device{ID: id, Kind: core.DeviceKindBrowser, SigningPub: a.SigningPublicKey, SealingPub: a.PublicKey, CloudID: a.ViewerDeviceID, Label: a.Label})
		}
	}
	if w.credentialSync != nil {
		devices, err := w.credentialSync.verifiedCarryOverDevices(ctx)
		if err != nil {
			log.Warn().Err(err).Msg("credential enrollment carry-over deferred")
			return result, nil
		}
		for _, d := range devices {
			id, err := core.DeviceID(d.IdentityPublicKey)
			if err != nil {
				return nil, err
			}
			result = append(result, core.Device{ID: id, Kind: core.DeviceKindDaemon, SigningPub: d.IdentityPublicKey, CloudID: d.DaemonID})
		}
	}
	return result, nil
}

func (s *daemonCredentialSync) verifiedCarryOverDevices(ctx context.Context) ([]credsync.Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	engine, err := s.engine(ctx)
	if err != nil {
		return nil, err
	}
	return engine.VerifiedDevices(ctx)
}
