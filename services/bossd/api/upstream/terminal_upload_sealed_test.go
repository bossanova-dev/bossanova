package upstream

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/streamseal"
)

func TestOpensSealedUploadChunks(t *testing.T) {
	for _, bad := range []string{"", "tampered", "wrong upload", "wrong sequence", "plaintext", "forged size", "dropped tail"} {
		t.Run(bad, func(t *testing.T) {
			sender := &recordingChatSender{}
			mgr, dir := newRealManager(t, sender)
			h := newUploadHarness(t, mgr)
			key := bytes.Repeat([]byte{6}, 32)
			opener, err := streamseal.NewFrameOpener(key, streamseal.ViewerUploadToDaemon, "sealed")
			if err != nil {
				t.Fatal(err)
			}
			h.client.attaches["sealed"] = &activeAttach{id: "sealed", chatID: "claude-1", writable: true, seal: &terminalSeal{uploadOpener: opener, revoked: make(chan struct{}), failed: make(chan struct{})}}
			out := make(chan *pb.TerminalServerMessage, 8)
			declared := uint64(6)
			if bad == "forged size" {
				declared = 3
			}
			h.client.handleUploadStart(t.Context(), &pb.TerminalUploadStart{AttachId: "sealed", UploadId: "up", Filename: "notes.txt", SizeBytes: declared}, out)
			select {
			case msg := <-out:
				t.Fatalf("start refused: %v", msg)
			default:
			}
			sealer, err := streamseal.NewFrameSealer(key, streamseal.ViewerUploadToDaemon, "sealed")
			if err != nil {
				t.Fatal(err)
			}
			inner := append([]byte{2}, []byte("up")...)
			inner = binary.BigEndian.AppendUint64(inner, 0)
			inner = binary.BigEndian.AppendUint64(inner, 6)
			payload := []byte("secret")
			if bad == "forged size" || bad == "dropped tail" {
				payload = payload[:3]
			}
			inner = append(inner, payload...)
			if bad == "wrong upload" {
				inner[1] = 'x'
			}
			if bad == "wrong sequence" {
				inner[10] = 1
			}
			counter, ciphertext, err := sealer.Seal(inner)
			if err != nil {
				t.Fatal(err)
			}
			data := binary.BigEndian.AppendUint64(nil, counter)
			data = append(data, ciphertext...)
			if bad == "tampered" {
				data[len(data)-1] ^= 1
			}
			if bad == "plaintext" {
				data = []byte("secret")
			}
			h.client.handleUploadChunk(t.Context(), &pb.TerminalUploadChunk{AttachId: "sealed", UploadId: "up", Data: data}, out)
			msg := <-out
			if bad == "" || bad == "dropped tail" {
				expected := int64(len(payload))
				if msg.GetUploadAck().GetBytesReceived() != uint64(expected) || dirBytes(t, dir) != expected {
					t.Fatalf("not opened: %v", msg)
				}
			} else if msg.GetUploadResult() == nil || msg.GetUploadResult().GetIsOk() || mgr.InFlight() != 0 || dirBytes(t, dir) != 0 {
				t.Fatalf("bad chunk not canceled: %v", msg)
			}
			sess := &terminalStreamSession{}
			h.client.handleUploadFinish(t.Context(), &pb.TerminalUploadFinish{AttachId: "sealed", UploadId: "up"}, out, sess)
			h.client.waitUploads(sess)
			result := (<-out).GetUploadResult()
			if result == nil || result.IsOk != (bad == "") {
				t.Fatalf("unexpected finish: %v", result)
			}
			if bad != "" && (len(sender.sent()) != 0 || dirBytes(t, dir) != 0) {
				t.Fatal("invalid upload delivered or retained")
			}
			mgr.Cancel("sealed", "up")
		})
	}
}

type revokingUploadManager struct {
	*stubUploadManager
	revoke func()
}

func (m revokingUploadManager) ClaimFinish(attachID, uploadID string) error {
	err := m.stubUploadManager.ClaimFinish(attachID, uploadID)
	m.revoke()
	return err
}

func TestSealedUploadFinishRechecksRevocation(t *testing.T) {
	for _, phase := range []string{"before claim", "after claim"} {
		t.Run(phase, func(t *testing.T) {
			revoked := make(chan struct{})
			stub := &stubUploadManager{}
			mgr := revokingUploadManager{stubUploadManager: stub, revoke: func() {}}
			if phase == "before claim" {
				close(revoked)
			} else {
				mgr.revoke = func() { close(revoked) }
			}
			h := newUploadHarness(t, mgr)
			h.client.attaches["sealed"] = &activeAttach{id: "sealed", writable: true, seal: &terminalSeal{revoked: revoked, failed: make(chan struct{})}}
			out := make(chan *pb.TerminalServerMessage, 8)
			sess := &terminalStreamSession{}
			h.client.handleUploadFinish(context.Background(), &pb.TerminalUploadFinish{AttachId: "sealed", UploadId: "up"}, out, sess)
			h.client.waitUploads(sess)
			if stub.finishCount() != 0 {
				t.Fatal("revoked viewer delivered upload")
			}
			canceled, _, _, _ := stub.snapshot()
			if len(canceled) != 1 || canceled[0] != "sealed/up" {
				t.Fatalf("upload not canceled: %v", canceled)
			}
			if phase == "before claim" && stub.claimCalls != 0 {
				t.Fatal("revoked viewer claimed upload")
			}
		})
	}
}
