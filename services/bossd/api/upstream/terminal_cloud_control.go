package upstream

import (
	"context"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/daemoncaps"
)

const (
	terminalPrivateReason               = "cloud control is private on this machine"
	terminalRepoPolicyChangedReason     = "cloud control changed for this repo"
	uploadReadOnlyReason                = "upload: cloud control is read-only on this machine"
	terminalCloudControlRecheckInterval = time.Second
)

// attachPolicyExit is the local rule that closed an open attach. The first
// rule to close it names the exit reason.
type attachPolicyExit int32

const (
	policyExitNone attachPolicyExit = iota
	policyExitPrivate
	policyExitRepoChanged
	policyExitEncryptionRequired
)

func terminalInputAllowed(mode config.CloudControlMode, sealed, encRequired bool) bool {
	return mode == config.CloudControlFull && (!encRequired || sealed)
}

func terminalAttachWritable(mode config.CloudControlMode, seal *terminalSeal, encRequired, readOnlyRequested bool) bool {
	if !terminalInputAllowed(mode, seal != nil, encRequired) || readOnlyRequested {
		return false
	}
	if seal != nil && seal.access != accessEditor {
		return false
	}
	return true
}

// terminalAttachAllowed applies both attach rules: private shows only sealed
// terminals, and encryption_required shows only sealed terminals in every
// mode. sealed means a sealed attach to an approved roster viewer.
func terminalAttachAllowed(mode config.CloudControlMode, encRequired, sealed bool) bool {
	return privateAllowed(mode, sealed) && (!encRequired || sealed)
}

// ownerSealed reports whether an attach is sealed to one of the owner's own
// devices. Only an owner seal opens a private terminal; a teammate seal does not.
func ownerSealed(seal *terminalSeal) bool {
	return seal != nil && !seal.isTeammate
}

// attachRefusal names the rule that refuses a new terminal attach, or "" when
// every rule admits it.
func attachRefusal(mode config.CloudControlMode, encRequired bool, seal *terminalSeal) string {
	if terminalAttachAllowed(mode, encRequired, seal != nil) && privateAllowed(mode, ownerSealed(seal)) {
		return ""
	}
	if seal != nil {
		return terminalPrivateReason
	}
	return terminalRefusalReason(mode, encRequired)
}

func privateAllowed(mode config.CloudControlMode, sealed bool) bool {
	return mode != config.CloudControlPrivate || sealed
}

// terminalRefusalReason names the rule that refuses a new attach.
func terminalRefusalReason(mode config.CloudControlMode, encRequired bool) string {
	if encRequired {
		return daemoncaps.DeviceVerificationRequiredReason
	}
	if mode == config.CloudControlPrivate {
		return terminalPrivateReason
	}
	return daemoncaps.DeviceVerificationRequiredReason
}

func (s *activeAttach) policyExitReason() string {
	switch attachPolicyExit(s.policyExit.Load()) {
	case policyExitRepoChanged:
		return terminalRepoPolicyChangedReason
	case policyExitEncryptionRequired:
		return daemoncaps.DeviceVerificationRequiredReason
	default:
		return terminalPrivateReason
	}
}

func (c *TerminalStreamClient) refuseCloudUploadWithReason(ctx context.Context, outbound chan<- *pb.TerminalServerMessage, attachID, uploadID, reason string) {
	if c.uploads != nil {
		c.uploads.Cancel(attachID, uploadID)
	}
	c.failUpload(ctx, outbound, attachID, uploadID, reason, false)
}

// handleInput routes a TerminalInputCommand to the matching attach. Drops
// silently if the attach_id is unknown — bosso may have reordered messages
// past a Close, or the attach exited on the daemon side before the input
// landed.
func (c *TerminalStreamClient) handleInput(cmd *pb.TerminalInputCommand) {
	state := c.lookupAttach(cmd.GetAttachId())
	if state == nil {
		c.logger.Debug().Str("attach_id", cmd.GetAttachId()).Msg("terminal stream: input for unknown attach; dropping")
		return
	}
	data := cmd.GetData()
	if state.seal != nil {
		if !cmd.GetIsSealed() && encryptionRequired(c.cloudControl) {
			state.inputRefused.Do(func() {
				c.logger.Info().Str("attach_id", state.id).Str("reason", daemoncaps.DeviceVerificationRequiredReason).Msg("cloud terminal input refused")
			})
			state.seal.fail(daemoncaps.DeviceVerificationRequiredReason)
			return
		}
		var err error
		data, err = state.seal.input(cmd)
		if err != nil {
			state.seal.fail(terminalFrameInvalid)
			return
		}
	}
	mode, encRequired := c.attachPolicy(context.Background(), state)
	if !state.writable || !terminalInputAllowed(mode, state.seal != nil, encRequired) || state.outputRefused.Load() {
		return
	}
	if err := state.attach.Input(data); err != nil {
		c.logger.Debug().Err(err).Str("attach_id", cmd.GetAttachId()).Msg("terminal stream: input write failed")
	}
}

// handleResize routes a TerminalResizeCommand to the matching attach.
func (c *TerminalStreamClient) handleResize(cmd *pb.TerminalResizeCommand) {
	state := c.lookupAttach(cmd.GetAttachId())
	if state == nil {
		c.logger.Debug().Str("attach_id", cmd.GetAttachId()).Msg("terminal stream: resize for unknown attach; dropping")
		return
	}
	mode, encRequired := c.attachPolicy(context.Background(), state)
	if !state.writable || !terminalInputAllowed(mode, state.seal != nil, encRequired) || state.outputRefused.Load() {
		return
	}
	if err := state.attach.Resize(cmd.GetCols(), cmd.GetRows()); err != nil {
		c.logger.Debug().Err(err).Str("attach_id", cmd.GetAttachId()).Msg("terminal stream: resize failed")
	}
}

func (s *activeAttach) refuseOutput() {
	if s.outputRefused.CompareAndSwap(false, true) {
		if s.outputStopped != nil {
			close(s.outputStopped)
		}
	}
}

// runWriter drains outbound onto the stream. Returns when outbound is
// closed (the openStream teardown path) or stream.Send fails.
func (c *TerminalStreamClient) runWriter(ctx context.Context, stream terminalBidiStream, outbound <-chan *pb.TerminalServerMessage) {
	refused := make(map[string]string)
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-outbound:
			if !ok {
				return
			}
			if data := msg.GetData(); data != nil && c.refuseTerminalData(ctx, data, refused) {
				continue
			}
			exit := msg.GetExited()
			if exit != nil && refused[exit.GetAttachId()] != "" {
				reason := refused[exit.GetAttachId()]
				delete(refused, exit.GetAttachId())
				msg = &pb.TerminalServerMessage{Msg: &pb.TerminalServerMessage_Exited{Exited: &pb.TerminalAttachExited{
					AttachId: exit.GetAttachId(), ExitCode: -1, Reason: reason,
				}}}
			}
			if err := stream.Send(msg); err != nil {
				c.logger.Debug().Err(err).Msg("terminal stream send failed; writer exiting")
				return
			}
			if exit != nil {
				c.retireWrittenAttach(exit)
			}
		}
	}
}

// terminalPolicyFor is one terminal decision for the repo: its mode and
// whether encryption is required from a single settings read. A missing policy
// fails closed to read-only and encryption required.
func terminalPolicyFor(ctx context.Context, policy CloudControlPolicy, repoID string) (config.CloudControlMode, bool) {
	if policy == nil {
		return config.CloudControlReadOnly, true
	}
	mode, encRequired := policy.TerminalPolicy(ctx, repoID)
	return config.ResolveCloudControl(string(mode)), encRequired
}

// closedByPolicy reports whether a local rule has already closed the attach,
// so nothing more may ride on it.
func (s *activeAttach) closedByPolicy() bool {
	return s.outputRefused.Load() || s.policyExit.Load() != int32(policyExitNone)
}

func (c *TerminalStreamClient) attachMode(ctx context.Context, state *activeAttach) config.CloudControlMode {
	mode, _ := c.attachPolicy(ctx, state)
	return mode
}

// attachPolicy re-reads both local rules for an open attach and closes it
// when either no longer allows it.
func (c *TerminalStreamClient) attachPolicy(ctx context.Context, state *activeAttach) (config.CloudControlMode, bool) {
	if state == nil {
		return config.CloudControlReadOnly, true
	}
	mode, encRequired := terminalPolicyFor(ctx, c.cloudControl, state.repoID)
	state.applyCloudControlMode(mode, encRequired)
	return mode, encRequired
}

func (s *activeAttach) applyCloudControlMode(mode config.CloudControlMode, encRequired bool) {
	var exit attachPolicyExit
	switch {
	case encRequired && s.seal == nil:
		exit = policyExitEncryptionRequired
	case !privateAllowed(mode, s.privateSealed):
		exit = policyExitPrivate
	case s.writable && !terminalInputAllowed(mode, s.seal != nil, encRequired):
		exit = policyExitRepoChanged
	default:
		return
	}
	s.policyExit.CompareAndSwap(int32(policyExitNone), int32(exit))
	s.refuseOutput()
}

func (c *TerminalStreamClient) recheckIdleAttach(ctx context.Context, state *activeAttach) bool {
	if policy, ok := c.cloudControl.(interface {
		idleTerminalPolicy(context.Context, string) (config.CloudControlMode, bool)
	}); ok {
		mode, encRequired := policy.idleTerminalPolicy(ctx, state.repoID)
		state.applyCloudControlMode(mode, encRequired)
		return state.outputRefused.Load()
	}
	return c.attachOutputRefused(ctx, state)
}

func (c *TerminalStreamClient) attachOutputRefused(ctx context.Context, state *activeAttach) bool {
	if state.outputRefused.Load() {
		return true
	}
	c.attachMode(ctx, state)
	return state.outputRefused.Load()
}

func (c *TerminalStreamClient) refuseTerminalData(ctx context.Context, data *pb.TerminalDataChunk, refused map[string]string) bool {
	id := data.GetAttachId()
	state := c.lookupOutputAttach(id)
	if state == nil {
		return true
	}
	if state.seal != nil {
		if reason := state.seal.stopReason(); reason != "" {
			refused[id] = reason
			state.refuseOutput()
			return true
		}
	}
	mode, encRequired := c.attachPolicy(ctx, state)
	if refused[id] != "" || state.policyExit.Load() != int32(policyExitNone) || state.outputRefused.Load() || !terminalAttachAllowed(mode, encRequired, data.GetIsSealed()) {
		if !terminalAttachAllowed(mode, encRequired, data.GetIsSealed()) {
			exit := policyExitPrivate
			if encRequired {
				exit = policyExitEncryptionRequired
			}
			state.policyExit.CompareAndSwap(int32(policyExitNone), int32(exit))
		}
		if refused[id] == "" {
			refused[id] = state.policyExitReason()
		}
		state.refuseOutput()
		return true
	}
	return false
}

func (c *TerminalStreamClient) retireWrittenAttach(exit *pb.TerminalAttachExited) {
	c.mu.Lock()
	state := c.attaches[exit.GetAttachId()]
	if state == nil || state.forwardedExit.Load() != exit {
		c.mu.Unlock()
		return
	}
	delete(c.attaches, state.id)
	c.mu.Unlock()
	if state.seal != nil {
		state.seal.destroy()
	}
}
