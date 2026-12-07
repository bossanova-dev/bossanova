package upstream

import (
	"context"
	"encoding/binary"
	"errors"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func (c *TerminalStreamClient) openUploadChunk(cmd *pb.TerminalUploadChunk) ([]byte, uint64, error) {
	state := c.lookupAttach(cmd.AttachId)
	if state == nil || state.seal == nil {
		return cmd.Data, 0, nil
	}
	s := state.seal
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.revoked:
		return nil, 0, errors.New(terminalFrameInvalid)
	default:
	}
	if s.reason != "" || s.uploadOpener == nil || len(cmd.Data) < 24 {
		return nil, 0, errors.New(terminalFrameInvalid)
	}
	plain, err := s.uploadOpener.Open(binary.BigEndian.Uint64(cmd.Data[:8]), cmd.Data[8:])
	if err != nil {
		return nil, 0, err
	}
	n := len(cmd.UploadId)
	if len(plain) <= 17+n || int(plain[0]) != n || string(plain[1:1+n]) != cmd.UploadId || binary.BigEndian.Uint64(plain[1+n:9+n]) != cmd.Seq {
		return nil, 0, errors.New(terminalFrameInvalid)
	}
	sizeBytes := binary.BigEndian.Uint64(plain[9+n : 17+n])
	if sizeBytes == 0 {
		return nil, 0, errors.New(terminalFrameInvalid)
	}
	return plain[17+n:], sizeBytes, nil
}

func (c *TerminalStreamClient) refuseStoppedSealedUpload(ctx context.Context, out chan<- *pb.TerminalServerMessage, state *activeAttach, uploadID string) bool {
	if state == nil || state.seal == nil {
		return false
	}
	reason := state.seal.stopReason()
	if reason == "" {
		return false
	}
	c.uploads.Cancel(state.id, uploadID)
	c.failUpload(ctx, out, state.id, uploadID, reason, false)
	return true
}
