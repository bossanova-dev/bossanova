package upstream

import (
	"context"
	"sync"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/daemoncaps"
)

const (
	// uploadOnlyReadOnlyReason is the exit an upload-only attach reports when
	// the repository's cloud control cannot accept a file.
	uploadOnlyReadOnlyReason = "cloud control is read-only on this machine"
	// uploadOnlyViewerReason is the exit when the sealed-to device has viewer access.
	uploadOnlyViewerReason = "upload: this device has view-only access"
)

// uploadOnlyAttach stands in for the PTY on a chat reply box's upload
// channel. It spawns nothing, so the agent's tmux window keeps its size and
// nothing reaches its input line; the attach exists only so upload frames
// have a registered chat and the ordinary pump, close and teardown paths
// apply unchanged.
type uploadOnlyAttach struct {
	id     string
	output chan *pb.TerminalDataChunk
	exited chan *pb.TerminalAttachExited
	once   sync.Once
}

func newUploadOnlyAttach(id string) *uploadOnlyAttach {
	return &uploadOnlyAttach{
		id:     id,
		output: make(chan *pb.TerminalDataChunk),
		exited: make(chan *pb.TerminalAttachExited, 1),
	}
}

func (a *uploadOnlyAttach) Output() <-chan *pb.TerminalDataChunk    { return a.output }
func (a *uploadOnlyAttach) Exited() <-chan *pb.TerminalAttachExited { return a.exited }
func (a *uploadOnlyAttach) Input([]byte) error                      { return nil }
func (a *uploadOnlyAttach) Resize(uint32, uint32) error             { return nil }

func (a *uploadOnlyAttach) Close() error {
	a.once.Do(func() {
		a.exited <- &pb.TerminalAttachExited{AttachId: a.id, Reason: "closed"}
		close(a.output)
	})
	return nil
}

// handleUploadOnlyAttach registers a chat's upload channel. It resolves the
// chat's repository exactly as a terminal attach does, refuses unless cloud
// control is full, and never wakes the chat: a file can wait for a send
// whether or not the agent is running.
func (c *TerminalStreamClient) handleUploadOnlyAttach(ctx context.Context, cmd *pb.TerminalAttachCommand, outbound chan<- *pb.TerminalServerMessage) {
	attachID, chatID := cmd.GetAttachId(), cmd.GetChatId()
	seal, sealedKey, sealReason := c.prepareAttachSeal(ctx, cmd)
	if sealReason != "" {
		c.sendExited(ctx, outbound, attachID, sealReason)
		return
	}
	sealOwned := seal != nil
	defer func() {
		if sealOwned {
			seal.destroy()
		}
	}()
	if c.uploads == nil {
		c.sendExited(ctx, outbound, attachID, "upload: not supported by this daemon")
		return
	}
	if cmd.GetActingUserId() == "" {
		c.sendExited(ctx, outbound, attachID, "upload attach: no acting user")
		return
	}
	repoID, reason := c.attachTargetRepo(ctx, chatID)
	if reason != "" {
		c.sendExited(ctx, outbound, attachID, reason)
		return
	}
	mode, encRequired := terminalPolicyFor(ctx, c.cloudControl, repoID)
	if encRequired && seal == nil {
		c.sendExited(ctx, outbound, attachID, daemoncaps.DeviceVerificationRequiredReason)
		return
	}
	if !terminalInputAllowed(mode, seal != nil, encRequired) {
		if mode == config.CloudControlPrivate {
			c.sendExited(ctx, outbound, attachID, terminalPrivateReason)
			return
		}
		c.sendExited(ctx, outbound, attachID, uploadOnlyReadOnlyReason)
		return
	}
	// bosso sets the read-only hint on every non-editor scope, upload included,
	// so an upload-only attach is narrowed by the sealed-to device alone.
	if !terminalAttachWritable(mode, seal, encRequired, false) {
		c.sendExited(ctx, outbound, attachID, uploadOnlyViewerReason)
		return
	}
	attachCtx, cancel := context.WithCancel(ctx)
	state := &activeAttach{
		repoID:        repoID,
		writable:      true,
		seal:          seal,
		uploadOnly:    true,
		actingUserID:  cmd.GetActingUserId(),
		id:            attachID,
		outputStopped: make(chan struct{}),
		chatID:        chatID,
		attach:        newUploadOnlyAttach(attachID),
		cancel:        cancel,
	}
	sealOwned = false
	start, ok := c.registerAttach(attachCtx, state, outbound)
	if !ok {
		return
	}
	if !c.publishSealedKey(ctx, state, outbound, sealedKey) {
		start()
		<-state.done
		c.sendExited(ctx, outbound, attachID, state.seal.failureReason())
		return
	}
	start()
	c.logger.Debug().Str("attach_id", attachID).Str("chat_id", chatID).Msg("terminal stream: upload-only attach opened")
}
