package upstream

import (
	"context"
	"crypto/sha256"
	"errors"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/proto"
)

var errOrganizationTrustNeedsOwnerDevice = errors.New("only one of this machine owner's own signing devices can trust an organization roster")

// dispatchUpdateDaemonSettings applies a settings update. A trusted
// organization roster head in it anchors the organization roster first, and
// only when one of the owner's own devices signed the command: bosso alone, an
// unsigned command, a hosted service or a teammate can never choose which roster this machine
// trusts, whatever the encryption mode.
func (c *StreamClient) dispatchUpdateDaemonSettings(ctx context.Context, cmdID string, cmd *pb.OrchestratorCommand, outbound chan<- *pb.DaemonEvent) *pb.DaemonEvent {
	update := cmd.GetUpdateDaemonSettings().GetUpdate()
	trust := update.GetTrustedOrganizationRosterHead()
	if trust == nil {
		return c.dispatchDaemonSettings(ctx, cmdID, outbound, func(h DaemonSettingsHandler) (*pb.DaemonSettingsResult, error) {
			return h.UpdateDaemonSettings(ctx, update)
		})
	}
	ctx, err := c.ownerSignedContext(ctx, cmd)
	if err != nil {
		return commandErrCode(cmdID, err.Error(), pb.CommandResult_ERROR_CODE_DEVICE_VERIFICATION_REQUIRED)
	}
	return c.dispatchDaemonSettings(ctx, cmdID, outbound, func(h DaemonSettingsHandler) (*pb.DaemonSettingsResult, error) {
		if trust.GetOrganizationId() == "" || len(trust.GetEntryHash()) != sha256.Size {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("trusted organization roster head needs an organization id and a full 32-byte entry hash"))
		}
		if c.organizationRoster == nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("organization roster trust unavailable"))
		}
		if _, err := c.organizationRoster.TrustHead(ctx, trust.GetOrganizationId(), [32]byte(trust.GetEntryHash())); err != nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, err)
		}
		rest := proto.CloneOf(update)
		rest.TrustedOrganizationRosterHead = nil
		if proto.Size(rest) == 0 {
			return h.GetDaemonSettings(ctx)
		}
		return h.UpdateDaemonSettings(ctx, rest)
	})
}

// ownerSignedContext requires cmd to carry a viewer signature from one of the
// machine owner's own devices that may sign rosters, never a hosted service's.
// Admission has already verified signed commands
// when encryption is required; otherwise the signature is verified here.
func (c *StreamClient) ownerSignedContext(ctx context.Context, cmd *pb.OrchestratorCommand) (context.Context, error) {
	d, ok := signerDecisionFromContext(ctx)
	if !ok {
		if c.viewerCommands == nil {
			return ctx, errOrganizationTrustNeedsOwnerDevice
		}
		verified, err := c.viewerCommands.Authorize(ctx, cmd)
		if err != nil {
			return ctx, errOrganizationTrustNeedsOwnerDevice
		}
		d = signerDecisionFor(verified.Approval)
		ctx = withSignerDecision(ctx, d)
	}
	if d.isTeammate || d.access != accessEditor || !d.canSignRosters {
		return ctx, errOrganizationTrustNeedsOwnerDevice
	}
	return ctx, nil
}
