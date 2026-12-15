package server

import (
	"bytes"
	"context"
	"errors"

	"connectrpc.com/connect"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/deviceroster"
)

// Credential keys remain distinct from roster sealing keys: a roster grant
// permits the fingerprint ceremony, but cannot authenticate a credential key.
func (s *Server) requireCredentialRosterMember(ctx context.Context, entry *pb.AgentCredentialDevice) error {
	if s.rosterDevices == nil {
		return nil
	}
	details, err := s.rosterDevices.Devices(ctx)
	if err != nil {
		return deviceError(err)
	}
	switch details.Status.State {
	case deviceroster.Member:
		for _, d := range details.Devices {
			member := d.Device
			if member.Active && member.Kind == core.DeviceKindDaemon && member.CloudID == entry.DaemonId && bytes.Equal(member.SigningPub, entry.IdentityPublicKey) {
				return nil
			}
		}
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("approve this daemon on the device roster with boss devices approve before confirming its credential fingerprint"))
	case deviceroster.ResetPending:
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("this account's devices were reset; trust the reset with boss devices trust-reset, then rejoin"))
	case deviceroster.Unverified:
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("device roster is not verified; reconnect before confirming credential fingerprints"))
	default:
		return nil
	}
}
