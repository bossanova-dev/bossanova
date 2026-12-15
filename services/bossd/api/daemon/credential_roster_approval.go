package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"errors"
	"time"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/devicekey"
)

// ApproveRosterMembers approves the pending credential enrollment of every
// active roster daemon, so a daemon that joined the roster needs no separate
// fingerprint confirmation. The roster join already authenticated the
// daemon's identity key with a compared SAS code, and the enrollment request
// signature binds the device key to that identity. The typed fingerprint added
// only freshness, which docs/security/terminal-encryption.md weighs. Only an
// enrolled roster member approves.
func (d *CredentialDeviceService) ApproveRosterMembers(ctx context.Context) error {
	if d == nil {
		return nil
	}
	approved, err := d.approveRosterMembers(ctx)
	if approved > 0 {
		d.trustChanged(ctx)
	}
	return err
}

func (d *CredentialDeviceService) approveRosterMembers(ctx context.Context) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.config.Roster == nil || d.config.Client == nil || d.config.LoadKey == nil || len(d.config.IdentityKey) != ed25519.PrivateKeySize {
		return 0, nil
	}
	roster, err := d.config.Roster.CredentialDevices()
	if err != nil {
		return 0, err
	}
	if !isActiveRosterDaemon(roster, ed25519.PublicKey(d.config.IdentityKey[ed25519.SeedSize:]), d.config.DaemonID) {
		return 0, nil
	}
	key, err := d.config.LoadKey(d.config.DaemonID)
	if err != nil {
		return 0, err
	}
	devices, err := d.list(ctx)
	if err != nil {
		return 0, err
	}
	if !ownRowEnrolled(devices, d.config.DaemonID, key.PublicKey().Bytes()) {
		return 0, nil
	}
	now := d.now()
	approved := 0
	var errs []error
	for _, entry := range devices {
		if entry.DaemonId == d.config.DaemonID || entry.Status != "pending" {
			continue
		}
		if refusal := rosterApprovalRefusal(entry, roster, now); refusal != "" {
			d.logger().Debug().Str("daemon_id", entry.DaemonId).Str("reason", refusal).Msg("credential enrollment not approved automatically")
			continue
		}
		if _, err := d.approve(ctx, entry); err != nil {
			errs = append(errs, err)
			continue
		}
		approved++
	}
	return approved, errors.Join(errs...)
}

func isActiveRosterDaemon(roster map[string]core.Device, identity ed25519.PublicKey, daemonID string) bool {
	m, ok := roster[string(identity)]
	return ok && m.Active && m.Kind == core.DeviceKindDaemon && m.CloudID == daemonID && bytes.Equal(m.SigningPub, identity)
}

func ownRowEnrolled(devices []*pb.AgentCredentialDevice, daemonID string, devicePub []byte) bool {
	for _, entry := range devices {
		if entry.DaemonId == daemonID {
			return entry.Status == "enrolled" && subtle.ConstantTimeCompare(entry.DevicePublicKey, devicePub) == 1
		}
	}
	return false
}

// rosterApprovalRefusal names why entry may not be approved automatically, or
// returns "" when its identity is an active roster daemon bound to the same
// daemon ID and that identity signed the request for this device key.
func rosterApprovalRefusal(entry *pb.AgentCredentialDevice, roster map[string]core.Device, now time.Time) string {
	switch {
	case entry.ExpiresAt == nil || !now.Before(entry.ExpiresAt.AsTime()):
		return "request expired"
	case !isActiveRosterDaemon(roster, entry.IdentityPublicKey, entry.DaemonId):
		return "not an active roster daemon with this daemon ID"
	case !devicekey.VerifyEnrollmentRequest(entry.IdentityPublicKey, devicekey.EnrollmentRequest{DaemonID: entry.DaemonId, DevicePub: entry.DevicePublicKey}, entry.RequestSignature):
		return "request signature does not verify"
	default:
		return ""
	}
}
