package upstream

import (
	"context"
	"errors"
	"fmt"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/daemoncaps"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/streamseal"
)

// Signed is a local opt-in, including for version-skewed web/CLI clients. The
// default full policy is unchanged; a compatibility transform must never widen
// this machine-owned restriction for an older cloud client. See
// docs/structure/contracts.md#skipping-a-bump-justify-it-in-the-diff.
func (c *StreamClient) authorizeSignedCommand(ctx context.Context, mode config.CloudControlMode, cmd *pb.OrchestratorCommand) (context.Context, *pb.DaemonEvent) {
	perEntrySignature := cmd.GetViewerSignature() != nil && (cmd.GetBroadcast() != nil || cmd.GetEmptyTrash() != nil)
	if mode != config.CloudControlSigned && !perEntrySignature {
		return ctx, nil
	}
	access, classified := daemoncaps.OrchestratorCommandAccess(cmd)
	if classified && access != daemoncaps.AccessControl && (cmd.GetViewerSignature() == nil || cmd.GetGetProofPageKey() != nil) {
		return ctx, nil
	}
	verified, err := c.viewerCommands.Authorize(ctx, cmd)
	if err != nil {
		c.logger.Info().Str("command_id", cmd.GetCommandId()).Str("command_type", fmt.Sprintf("%T", cmd.GetCmd())).Msg("signed cloud control refused")
		return ctx, commandErrCode(cmd.GetCommandId(), daemoncaps.CloudControlSignedText(c.hostname)+"; "+viewerSignatureCause(err), pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED)
	}
	if verified.Approval.IsTeammate {
		if !daemoncaps.TeammateMayRun(cmd) {
			return ctx, teammateRefusal(cmd)
		}
		ctx = context.WithValue(ctx, teammateCommandKey{}, true)
	}
	return domain.WithVerifiedViewerCommand(ctx), nil
}

// teammateCommandKey marks a command a teammate signed, so the scope check
// runs again on the opened content of a sealed command.
type teammateCommandKey struct{}

func teammateRefusal(cmd *pb.OrchestratorCommand) *pb.DaemonEvent {
	return commandErrCode(cmd.GetCommandId(), "teammate scope does not permit this command", pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED)
}

func viewerSignatureCause(err error) string {
	for _, cause := range []error{streamseal.ErrViewerSignatureMissing, streamseal.ErrViewerSignatureInvalid, streamseal.ErrViewerSignatureWrongDaemon, streamseal.ErrViewerSignatureExpired, streamseal.ErrViewerSignatureCommandMismatch, streamseal.ErrViewerSignatureUnknownDevice, ErrViewerCommandReplay} {
		if errors.Is(err, cause) {
			return cause.Error()
		}
	}
	return "viewer command signature: verification unavailable"
}
