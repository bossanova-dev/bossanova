package credsync

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"maps"
	"slices"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossd/internal/devicekey"
)

// CredentialRoster projects locally verified daemon signing keys to active membership.
// A nil map means no roster has been verified; errors must never enable legacy fallback.
type CredentialRoster interface {
	CredentialDevices() (map[string]core.Device, error)
}

// RosterPins resolves a daemon's signing identity from its local pin, else
// from the active daemon entry the verified roster binds to that daemon ID.
// The roster replaces the manual fingerprint pin: joining it already required
// a compared SAS code. A local pin always wins, and any read error other than
// a missing pin fails closed.
func RosterPins(local PinLookup, roster CredentialRoster) PinLookup {
	return func(daemonID string) (ed25519.PublicKey, error) {
		pin, err := local(daemonID)
		if err == nil || roster == nil || (!errors.Is(err, ErrNotFound) && !errors.Is(err, devicekey.ErrNotFound)) {
			return pin, err
		}
		members, rosterErr := roster.CredentialDevices()
		if rosterErr != nil {
			return nil, rosterErr
		}
		var found ed25519.PublicKey
		for identity, m := range members {
			if !m.Active || m.Kind != core.DeviceKindDaemon || m.CloudID != daemonID || len(m.SigningPub) != ed25519.PublicKeySize || identity != string(m.SigningPub) {
				continue
			}
			if found != nil {
				return nil, fmt.Errorf("credential sync: daemon %q has more than one active roster identity", daemonID)
			}
			found = m.SigningPub
		}
		if found == nil {
			return nil, err
		}
		return found, nil
	}
}

func (e *Engine) pinnedIdentity(daemonID string) (ed25519.PublicKey, error) {
	return RosterPins(e.trust.PinnedIdentity, e.config.Roster)(daemonID)
}

func (e *Engine) rosterDevices(devices []Device) ([]Device, map[string]core.Device, error) {
	if e.config.Roster == nil {
		return devices, nil, nil
	}
	roster, err := e.config.Roster.CredentialDevices()
	if err != nil || roster == nil {
		return devices, roster, err
	}
	result := append([]Device(nil), devices...)
	for i, d := range result {
		member, known := roster[string(d.IdentityPublicKey)]
		active := known && member.Active && member.CloudID == d.DaemonID
		switch {
		case known && !member.Active:
			result[i].Status = "revoked"
		case d.Status == "revoked":
			result[i].Status = "pending"
			if active {
				result[i].Status = "enrolled"
			}
		}
	}
	return result, roster, nil
}

func (e *Engine) recipients(devices []Device, roster map[string]core.Device) ([]Device, error) {
	verified, err := e.verifiedDevices(devices)
	if err != nil || roster == nil {
		return verified, err
	}
	result := make([]Device, 0, len(verified))
	self := false
	for _, d := range verified {
		member := roster[string(d.IdentityPublicKey)]
		pin, pinErr := e.trust.PinnedIdentity(d.DaemonID)
		if member.Active && member.CloudID == d.DaemonID && (pinErr != nil || bytes.Equal(pin, d.IdentityPublicKey)) {
			result = append(result, d)
			self = self || d.DaemonID == e.config.DaemonID
		}
	}
	if !self {
		return nil, ErrOwnDeviceUnverified
	}
	return result, nil
}

// VerifiedDevices exposes only enrolled devices admitted by the local pinned chain.
func (e *Engine) VerifiedDevices(ctx context.Context) ([]Device, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	devices, err := e.remote.ListDevices(ctx)
	if err != nil {
		return nil, err
	}
	verified, err := e.verifiedDevices(devices)
	if err != nil {
		return nil, err
	}
	var pinned []Device
	for _, d := range verified {
		pin, pinErr := e.trust.PinnedIdentity(d.DaemonID)
		if pinErr == nil && bytes.Equal(pin, d.IdentityPublicKey) {
			pinned = append(pinned, d)
		}
	}
	return pinned, nil
}

func (e *Engine) restrictPendingSeals(proposal *KeyRotation, devices []Device, roster map[string]core.Device) error {
	if roster == nil {
		return nil
	}
	recipients, err := e.recipients(devices, roster)
	if err != nil {
		return err
	}
	allowed := make(map[string]bool, len(recipients))
	for _, d := range recipients {
		allowed[d.DaemonID] = true
	}
	seals := make([]KeySeal, 0, len(proposal.Seals))
	for _, seal := range proposal.Seals {
		if allowed[seal.DaemonID] {
			seals = append(seals, seal)
		}
	}
	if !allowed[e.config.DaemonID] {
		return errors.New("credential sync: pending rotation signer is not an active roster daemon")
	}
	proposal.Seals = seals
	return nil
}

func (e *Engine) restrictPendingRotation(ctx context.Context, proposal *KeyRotation) error {
	if e.config.Roster == nil {
		return nil
	}
	roster, err := e.config.Roster.CredentialDevices()
	if err != nil || roster == nil {
		return err
	}
	devices, err := e.remote.ListDevices(ctx)
	if err != nil {
		return err
	}
	devices, roster, err = e.rosterDevices(devices)
	if err != nil {
		return err
	}
	return e.restrictPendingSeals(proposal, devices, roster)
}

// rosterRotationAttempts bounds rotations lost to competing generations within
// one call; the caller retries after ErrConflict and never publishes meanwhile.
const rosterRotationAttempts = 3

// rotateRosterRevocations keeps rotating until the current generation's seal
// attests every locally known roster revocation. A competing generation that
// won the CAS without that attestation may still be sealed to a revoked device,
// so it is never accepted as safe: revocation wins, or the call fails closed.
func (e *Engine) rotateRosterRevocations(ctx context.Context, roster map[string]core.Device, recipients []Device) error {
	for range rosterRotationAttempts {
		if !e.missingRosterExclusion(roster) {
			return nil
		}
		if err := e.roll(ctx, "", recipients); err != nil {
			return err
		}
	}
	if e.missingRosterExclusion(roster) {
		return fmt.Errorf("credential sync: generation %d still shares a key with a roster-revoked device: %w", e.generation, ErrConflict)
	}
	return nil
}

func (e *Engine) missingRosterExclusion(roster map[string]core.Device) bool {
	for identity, member := range roster {
		if !member.Active && !e.excludedRevocations[identity] {
			return true
		}
	}
	return false
}

// rosterExclusions lists the roster-revoked identities absent from recipients,
// read fresh so a revocation that arrived mid-rotation is attested only when
// it really was left out.
func (e *Engine) rosterExclusions(recipients []Device) (map[string]bool, error) {
	excluded := map[string]bool{}
	if e.config.Roster == nil {
		return excluded, nil
	}
	roster, err := e.config.Roster.CredentialDevices()
	if err != nil {
		return nil, err
	}
	for identity, member := range roster {
		if !member.Active {
			excluded[identity] = true
		}
	}
	for _, d := range recipients {
		delete(excluded, string(d.IdentityPublicKey))
	}
	return excluded, nil
}

func (e *Engine) setCredentialKey(opened openedKeySeal, generation int64) {
	e.key = opened.key
	e.generation = generation
	e.excludedRevocations = opened.excluded
}

func withoutIdentities(devices []Device, excluded map[string]bool) []Device {
	kept := make([]Device, 0, len(devices))
	for _, d := range devices {
		if !excluded[string(d.IdentityPublicKey)] {
			kept = append(kept, d)
		}
	}
	return kept
}

func sortedIdentities(set map[string]bool) [][]byte {
	identities := make([][]byte, 0, len(set))
	for _, identity := range slices.Sorted(maps.Keys(set)) {
		identities = append(identities, []byte(identity))
	}
	return identities
}
