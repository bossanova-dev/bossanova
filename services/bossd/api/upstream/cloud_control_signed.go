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
	refresh := cmd.GetListAccounts().GetShouldRefresh() && cmd.GetViewerSignature() != nil
	if classified && access != daemoncaps.AccessControl && !refresh {
		return ctx, nil
	}
	if err := c.viewerCommands.Verify(ctx, cmd); err != nil {
		c.logger.Info().Str("command_id", cmd.GetCommandId()).Str("command_type", fmt.Sprintf("%T", cmd.GetCmd())).Msg("signed cloud control refused")
		return ctx, commandErrCode(cmd.GetCommandId(), daemoncaps.CloudControlSignedText(c.hostname)+"; "+viewerSignatureCause(err), pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED)
	}
	return domain.WithVerifiedViewerCommand(ctx), nil
}

func viewerSignatureCause(err error) string {
	for _, cause := range []error{streamseal.ErrViewerSignatureMissing, streamseal.ErrViewerSignatureInvalid, streamseal.ErrViewerSignatureWrongDaemon, streamseal.ErrViewerSignatureExpired, streamseal.ErrViewerSignatureCommandMismatch, streamseal.ErrViewerSignatureUnknownDevice, ErrViewerCommandReplay} {
		if errors.Is(err, cause) {
			return cause.Error()
		}
	}
	return "viewer command signature: verification unavailable"
}
