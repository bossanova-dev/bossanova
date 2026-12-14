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

type enrolledDeviceChecker interface {
	HasOtherActiveDevice() bool
}

func (c *StreamClient) admitCommand(ctx context.Context, cmd *pb.OrchestratorCommand) (context.Context, *pb.OrchestratorCommand, *pb.DaemonEvent) {
	if encryptionRequired(c.cloudControl) {
		return c.admitEncryptedCommand(ctx, cmd)
	}
	return c.admitLegacyCommand(ctx, cmd)
}

func (c *StreamClient) admitEncryptedCommand(ctx context.Context, cmd *pb.OrchestratorCommand) (context.Context, *pb.OrchestratorCommand, *pb.DaemonEvent) {
	cmdID := cmd.GetCommandId()
	if cmd.GetAttach() != nil {
		return ctx, cmd, commandErrCode(cmdID, sessionAttachEncryptionRequiredReason, pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED)
	}
	class := daemoncaps.AdmissionOf(cmd)

	if class != daemoncaps.AdmitSystem && !c.hasEnrolledDevice() {
		c.logger.Info().
			Str("command_id", cmdID).
			Str("command_type", fmt.Sprintf("%T", cmd.GetCmd())).
			Str("admission", class.String()).
			Msg("cloud command refused: no enrolled device")
		return ctx, cmd, c.deviceVerificationRefusal(cmdID)
	}

	if (class == daemoncaps.AdmitSigned || class == daemoncaps.AdmitSignedSealed) && !daemoncaps.IsSealedPeerBroadcast(cmd) {
		verified, err := c.viewerCommands.Authorize(ctx, cmd)
		if err != nil {
			c.logger.Info().
				Str("command_id", cmdID).
				Str("command_type", fmt.Sprintf("%T", cmd.GetCmd())).
				Str("admission", class.String()).
				Str("cause", viewerSignatureCause(err)).
				Msg("cloud command refused: viewer signature")
			return ctx, cmd, c.deviceVerificationRefusal(cmdID)
		}
		d := signerDecisionFor(verified.Approval)
		if !signerMayRunCommand(d, cmd) {
			return ctx, cmd, signerAccessRefusal(cmd, d)
		}
		ctx = withSignerDecision(ctx, d)
		ctx = domain.WithVerifiedViewerCommand(ctx)
	}

	if daemoncaps.RequiresSealedBody(cmd) && !hasSealedBody(cmd) {
		c.logger.Info().
			Str("command_id", cmdID).
			Str("command_type", fmt.Sprintf("%T", cmd.GetCmd())).
			Str("admission", class.String()).
			Msg("cloud command refused: sealed body required")
		return ctx, cmd, c.deviceVerificationRefusal(cmdID)
	}

	ctx, refused := c.authorizeTargetAndAccess(ctx, cmd, false)
	if refused != nil {
		return ctx, cmd, refused
	}
	return c.openSealedCommand(ctx, cmd, true)
}

func (c *StreamClient) admitLegacyCommand(ctx context.Context, cmd *pb.OrchestratorCommand) (context.Context, *pb.OrchestratorCommand, *pb.DaemonEvent) {
	cmdID := cmd.GetCommandId()
	if cmd.GetCmd() == nil && cloudControlMode(c.cloudControl) == config.CloudControlFull {
		return ctx, cmd, commandErrCode(cmdID, daemoncaps.UnsupportedCommandText(c.hostname), pb.CommandResult_ERROR_CODE_UNIMPLEMENTED)
	}
	ctx, refused := c.authorizeTargetAndAccess(ctx, cmd, true)
	if refused != nil {
		return ctx, cmd, refused
	}
	return c.openSealedCommand(ctx, cmd, false)
}

func (c *StreamClient) authorizeTargetAndAccess(ctx context.Context, cmd *pb.OrchestratorCommand, allowOptionalPerEntrySig bool) (context.Context, *pb.DaemonEvent) {
	cmdID := cmd.GetCommandId()
	target, err := c.resolveTarget(ctx, cmd)
	if err != nil {
		machineProto := localModeProto(cloudControlMode(c.cloudControl))
		if !daemoncaps.CloudControlAllows(machineProto, cmd) {
			return ctx, commandErrCode(cmdID, c.cloudControlCommandRefusal(machineProto, cmd), pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED)
		}
		if cmd.GetAttach() != nil {
			return ctx, commandErrCode(cmdID, sessionNotFoundReason, pb.CommandResult_ERROR_CODE_NOT_FOUND)
		}
		return ctx, commandErrCode(cmdID, errCommandTarget.Error(), pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED)
	}
	if allowOptionalPerEntrySig && cmd.GetViewerSignature() != nil && (cmd.GetBroadcast() != nil || cmd.GetEmptyTrash() != nil) {
		verified, err := c.viewerCommands.Authorize(ctx, cmd)
		if err != nil {
			c.logger.Info().
				Str("command_id", cmdID).
				Str("command_type", fmt.Sprintf("%T", cmd.GetCmd())).
				Str("cause", viewerSignatureCause(err)).
				Msg("signed cloud control refused")
			return ctx, commandErrCode(cmdID, daemoncaps.DeviceVerificationRequiredText(c.hostname)+"; "+viewerSignatureCause(err), pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED)
		}
		d := signerDecisionFor(verified.Approval)
		if !signerMayRunCommand(d, cmd) {
			return ctx, signerAccessRefusal(cmd, d)
		}
		ctx = withSignerDecision(ctx, d)
		ctx = domain.WithVerifiedViewerCommand(ctx)
	}
	if !daemoncaps.CloudControlAllows(localModeProto(target.mode), cmd) {
		c.logger.Info().Str("command_id", cmdID).Str("command_type", fmt.Sprintf("%T", cmd.GetCmd())).Msg("cloud control refused")
		return ctx, commandErrCode(cmdID, c.targetRefusal(target, cmd), pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED)
	}
	ctx = c.authorizeTargetContext(ctx, target, cmd)
	if err := assertCommandTarget(ctx); err != nil {
		return ctx, commandErrCode(cmdID, err.Error(), pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED)
	}
	return ctx, nil
}

func (c *StreamClient) hasEnrolledDevice() bool {
	if checker, ok := c.deviceRoster.(enrolledDeviceChecker); ok {
		return checker.HasOtherActiveDevice()
	}
	return false
}

func (c *StreamClient) deviceVerificationRefusal(cmdID string) *pb.DaemonEvent {
	return commandErrCode(cmdID, daemoncaps.DeviceVerificationRequiredText(c.hostname), pb.CommandResult_ERROR_CODE_DEVICE_VERIFICATION_REQUIRED)
}

func viewerSignatureCause(err error) string {
	for _, cause := range []error{streamseal.ErrViewerSignatureMissing, streamseal.ErrViewerSignatureInvalid, streamseal.ErrViewerSignatureWrongDaemon, streamseal.ErrViewerSignatureExpired, streamseal.ErrViewerSignatureCommandMismatch, streamseal.ErrViewerSignatureUnknownDevice, ErrViewerCommandReplay} {
		if errors.Is(err, cause) {
			return cause.Error()
		}
	}
	return "viewer command signature: verification unavailable"
}

func (c *TerminalStreamClient) rejectUnadmittedTerminalMessage(ctx context.Context, msg *pb.TerminalClientMessage, outbound chan<- *pb.TerminalServerMessage) bool {
	state := c.lookupAttach(terminalMessageAttachID(msg))
	if refused, reason := c.admitTerminalMessage(ctx, msg, state); refused {
		c.handleTerminalAdmissionRefusal(ctx, msg, state, reason, outbound)
		return true
	}
	return false
}

func (c *TerminalStreamClient) admitTerminalMessage(ctx context.Context, msg *pb.TerminalClientMessage, state *activeAttach) (refused bool, reason string) {
	if daemoncaps.TerminalAdmissionOf(msg) == daemoncaps.AdmitSystem {
		return false, ""
	}
	if attach := msg.GetAttach(); attach != nil {
		return c.admitTerminalAttach(ctx, attach, state)
	}
	if msg == nil || msg.GetMsg() == nil {
		return true, daemoncaps.DeviceVerificationRequiredReason
	}
	return c.admitTerminalAttachFrame(ctx, msg, state)
}

func (c *TerminalStreamClient) admitTerminalAttach(ctx context.Context, cmd *pb.TerminalAttachCommand, _ *activeAttach) (bool, string) {
	if !encryptionRequired(c.cloudControl) {
		return false, ""
	}
	viewerID := cmd.GetViewerDeviceId()
	if viewerID == "" || !c.sealing.IsAvailable() {
		return true, daemoncaps.DeviceVerificationRequiredReason
	}
	revoked, unsubscribe := c.sealing.Approvals.Subscribe(viewerID)
	defer unsubscribe()
	approval, err := c.sealing.Approvals.Get(ctx, viewerID)
	if err != nil || approval == nil {
		return true, daemoncaps.DeviceVerificationRequiredReason
	}
	select {
	case <-revoked:
		return true, daemoncaps.DeviceVerificationRequiredReason
	default:
	}
	return false, ""
}

func (c *TerminalStreamClient) admitTerminalAttachFrame(ctx context.Context, msg *pb.TerminalClientMessage, state *activeAttach) (bool, string) {
	if state == nil {
		if msg.GetUploadStart() != nil || msg.GetUploadChunk() != nil || msg.GetUploadFinish() != nil {
			return false, ""
		}
		if encryptionRequired(c.cloudControl) {
			return true, daemoncaps.DeviceVerificationRequiredReason
		}
		return false, ""
	}

	mode, encRequired := c.attachPolicy(ctx, state)
	if encRequired && state.seal == nil {
		return true, daemoncaps.DeviceVerificationRequiredReason
	}
	if input := msg.GetInput(); input != nil && state.seal != nil && !input.GetIsSealed() {
		if encRequired {
			return true, daemoncaps.DeviceVerificationRequiredReason
		}
		return true, terminalFrameInvalid
	}
	if msg.GetInput() != nil && state.seal != nil {
		return false, ""
	}
	wireMode := targetModeProto(mode, encRequired && state.seal == nil)
	if daemoncaps.CloudControlAllowsTerminal(wireMode, msg) {
		return false, ""
	}
	return true, uploadReadOnlyReason
}

func (c *TerminalStreamClient) handleTerminalAdmissionRefusal(ctx context.Context, msg *pb.TerminalClientMessage, state *activeAttach, reason string, outbound chan<- *pb.TerminalServerMessage) {
	switch m := msg.GetMsg().(type) {
	case *pb.TerminalClientMessage_Attach:
		attachID := m.Attach.GetAttachId()
		if attachID == "" {
			c.logger.Warn().Msg("terminal stream: attach with empty attach_id; dropping")
			return
		}
		if state != nil {
			c.logger.Warn().Str("attach_id", attachID).Msg("terminal stream: duplicate attach_id; dropping")
			return
		}
		c.sendExited(ctx, outbound, attachID, reason)
	case *pb.TerminalClientMessage_Input:
		if state != nil {
			state.inputRefused.Do(func() {
				c.logger.Info().Str("attach_id", state.id).Str("reason", reason).Msg("cloud terminal input refused")
			})
			if state.seal != nil && !m.Input.GetIsSealed() {
				state.seal.fail(reason)
			}
		}
	case *pb.TerminalClientMessage_Resize:
		if state != nil {
			state.inputRefused.Do(func() {
				c.logger.Info().Str("attach_id", state.id).Str("reason", reason).Msg("cloud terminal resize refused")
			})
		}
	case *pb.TerminalClientMessage_UploadStart:
		c.refuseCloudUploadWithReason(ctx, outbound, m.UploadStart.GetAttachId(), m.UploadStart.GetUploadId(), reason)
	case *pb.TerminalClientMessage_UploadChunk:
		c.refuseCloudUploadWithReason(ctx, outbound, m.UploadChunk.GetAttachId(), m.UploadChunk.GetUploadId(), reason)
	case *pb.TerminalClientMessage_UploadFinish:
		c.refuseCloudUploadWithReason(ctx, outbound, m.UploadFinish.GetAttachId(), m.UploadFinish.GetUploadId(), reason)
	case *pb.TerminalClientMessage_UploadCancel:
		if c.uploads != nil {
			c.uploads.Cancel(m.UploadCancel.GetAttachId(), m.UploadCancel.GetUploadId())
		}
	default:
		c.logger.Warn().Msg("terminal stream: unknown client message; dropping")
	}
}

func terminalMessageAttachID(msg *pb.TerminalClientMessage) string {
	switch m := msg.GetMsg().(type) {
	case *pb.TerminalClientMessage_Attach:
		return m.Attach.GetAttachId()
	case *pb.TerminalClientMessage_Input:
		return m.Input.GetAttachId()
	case *pb.TerminalClientMessage_Resize:
		return m.Resize.GetAttachId()
	case *pb.TerminalClientMessage_Close:
		return m.Close.GetAttachId()
	case *pb.TerminalClientMessage_UploadStart:
		return m.UploadStart.GetAttachId()
	case *pb.TerminalClientMessage_UploadChunk:
		return m.UploadChunk.GetAttachId()
	case *pb.TerminalClientMessage_UploadFinish:
		return m.UploadFinish.GetAttachId()
	case *pb.TerminalClientMessage_UploadCancel:
		return m.UploadCancel.GetAttachId()
	default:
		return ""
	}
}
