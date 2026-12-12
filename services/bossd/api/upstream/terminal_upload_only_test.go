package upstream

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"os"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossd/internal/streamseal"
)

// attachUploadOnly opens a chat reply box's upload channel on uploadAttachID.
func attachUploadOnly(stream *fakeTerminalStream) {
	stream.recv <- &pb.TerminalClientMessage{
		Msg: &pb.TerminalClientMessage_Attach{Attach: &pb.TerminalAttachCommand{
			AttachId: uploadAttachID, ChatId: "claude-1", IsUploadOnly: true, ActingUserId: "user-alice",
		}},
	}
}

// uploadWhole sends one file in a single chunk and finishes it.
func uploadWhole(t *testing.T, stream *fakeTerminalStream, uploadID string, payload []byte) *pb.TerminalUploadResult {
	t.Helper()
	stream.recv <- &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_UploadStart{UploadStart: &pb.TerminalUploadStart{
		AttachId: uploadAttachID, UploadId: uploadID, Filename: "shot.png", SizeBytes: uint64(len(payload)),
	}}}
	stream.recv <- &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_UploadChunk{UploadChunk: &pb.TerminalUploadChunk{
		AttachId: uploadAttachID, UploadId: uploadID, Seq: 0, Data: payload,
	}}}
	if ack := waitForUploadFrame(t, stream).GetUploadAck(); ack == nil {
		t.Fatal("expected an ack before finish")
	}
	stream.recv <- &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_UploadFinish{UploadFinish: &pb.TerminalUploadFinish{
		AttachId: uploadAttachID, UploadId: uploadID,
	}}}
	result := waitForUploadFrame(t, stream).GetUploadResult()
	if result == nil {
		t.Fatal("expected an upload result")
	}
	return result
}

// waitForExit drains sent until the attach's exit frame arrives; the test's
// own deadline bounds the wait.
func waitForExit(t *testing.T, s *fakeTerminalStream) *pb.TerminalAttachExited {
	t.Helper()
	for {
		select {
		case m := <-s.sent:
			if exit := m.GetExited(); exit != nil {
				return exit
			}
		case <-t.Context().Done():
			t.Fatal("no exit frame before the test ended")
		}
	}
}

func TestUploadOnlyAttach_HoldsTheFileForASendAndSpawnsNoTerminal(t *testing.T) {
	t.Parallel()
	sender := &recordingChatSender{}
	mgr, dir := newRealManager(t, sender)
	h := newUploadHarness(t, mgr)
	stop := runClient(t, h.client)
	defer stop()
	stream := waitForStream(t, h.opener)

	attachUploadOnly(stream)
	result := uploadWhole(t, stream, "up-1", []byte("png bytes"))

	if !result.GetIsOk() {
		t.Fatalf("upload failed: %q", result.GetErrorMessage())
	}
	if h.factory.get(uploadAttachID) != nil {
		t.Fatal("an upload-only attach spawned a terminal attach")
	}
	if got := sender.sent(); len(got) != 0 {
		t.Fatalf("a deferred upload reached the composer: %q", got)
	}
	paths, err := mgr.Attachments("claude-1", "user-alice", []string{"up-1"})
	if err != nil {
		t.Fatalf("the finished upload does not resolve for its chat: %v", err)
	}
	if body, err := os.ReadFile(paths[0]); err != nil || string(body) != "png bytes" {
		t.Fatalf("held file = %q, %v (dir %s)", body, err, dir)
	}

	stream.recv <- &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_Close{Close: &pb.TerminalCloseCommand{AttachId: uploadAttachID}}}
	waitForExit(t, stream)
	if _, err := mgr.Attachments("claude-1", "user-alice", []string{"up-1"}); err != nil {
		t.Fatalf("closing the upload channel dropped a held file: %v", err)
	}
}

func TestUploadOnlyAttach_RefusedWithoutFullCloudControl(t *testing.T) {
	t.Parallel()
	for mode, reason := range map[config.CloudControlMode]string{
		config.CloudControlReadOnly: uploadOnlyReadOnlyReason,
		config.CloudControlPrivate:  terminalPrivateReason,
	} {
		mgr, _ := newRealManager(t, &recordingChatSender{})
		h := newUploadHarness(t, mgr)
		h.client.cloudControl = fixedCloudControl(mode)
		stop := runClient(t, h.client)
		stream := waitForStream(t, h.opener)

		attachUploadOnly(stream)
		if exit := waitForExit(t, stream); exit.GetReason() != reason {
			t.Fatalf("%s: exit reason = %q, want %q", mode, exit.GetReason(), reason)
		}
		stop()
	}
}

func TestUploadOnlyAttach_RefusedWithoutAnActingUser(t *testing.T) {
	t.Parallel()
	mgr, _ := newRealManager(t, &recordingChatSender{})
	h := newUploadHarness(t, mgr)
	stop := runClient(t, h.client)
	defer stop()
	stream := waitForStream(t, h.opener)

	stream.recv <- &pb.TerminalClientMessage{
		Msg: &pb.TerminalClientMessage_Attach{Attach: &pb.TerminalAttachCommand{
			AttachId: uploadAttachID, ChatId: "claude-1", IsUploadOnly: true,
		}},
	}
	if exit := waitForExit(t, stream); exit.GetReason() != "upload attach: no acting user" {
		t.Fatalf("exit reason = %q, want the missing acting user", exit.GetReason())
	}
}

func setupSealedUploadClient(t *testing.T, h *testHarness, approved bool) (*ecdh.PrivateKey, ed25519.PublicKey, *terminalViewerApprovals) {
	t.Helper()
	viewer, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub, identity, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	approvals := &terminalViewerApprovals{revoked: make(chan struct{})}
	if approved {
		approvals.public = viewer.PublicKey().Bytes()
	}
	h.client.sealing = TerminalSealingConfig{DaemonID: "daemon", IdentityKey: identity, Approvals: approvals}
	return viewer, pub, approvals
}

func attachSealedUploadOnly(stream *fakeTerminalStream) {
	stream.recv <- &pb.TerminalClientMessage{
		Msg: &pb.TerminalClientMessage_Attach{Attach: &pb.TerminalAttachCommand{
			AttachId: uploadAttachID, ChatId: "claude-1", IsUploadOnly: true, ActingUserId: "user-alice", ViewerDeviceId: "viewer",
		}},
	}
}

func sealUploadChunk(t *testing.T, sealer *streamseal.FrameSealer, uploadID string, seq, sizeBytes uint64, payload []byte) []byte {
	t.Helper()
	inner := append([]byte{byte(len(uploadID))}, []byte(uploadID)...)
	inner = binary.BigEndian.AppendUint64(inner, seq)
	inner = binary.BigEndian.AppendUint64(inner, sizeBytes)
	inner = append(inner, payload...)
	counter, ciphertext, err := sealer.Seal(inner)
	if err != nil {
		t.Fatal(err)
	}
	return append(binary.BigEndian.AppendUint64(nil, counter), ciphertext...)
}

func waitForFirstFrame(t *testing.T, s *fakeTerminalStream) *pb.TerminalServerMessage {
	t.Helper()
	select {
	case m := <-s.sent:
		return m
	case <-t.Context().Done():
		t.Fatal("no frame before the test ended")
		return nil
	}
}

func uploadWholeSealed(t *testing.T, stream *fakeTerminalStream, sealer *streamseal.FrameSealer, uploadID string, payload []byte) *pb.TerminalUploadResult {
	t.Helper()
	data := sealUploadChunk(t, sealer, uploadID, 0, uint64(len(payload)), payload)
	stream.recv <- &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_UploadStart{UploadStart: &pb.TerminalUploadStart{
		AttachId: uploadAttachID, UploadId: uploadID, Filename: "shot.png", SizeBytes: uint64(len(payload)),
	}}}
	stream.recv <- &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_UploadChunk{UploadChunk: &pb.TerminalUploadChunk{
		AttachId: uploadAttachID, UploadId: uploadID, Seq: 0, Data: data,
	}}}
	if ack := waitForUploadFrame(t, stream).GetUploadAck(); ack == nil {
		t.Fatal("expected an ack before finish")
	}
	stream.recv <- &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_UploadFinish{UploadFinish: &pb.TerminalUploadFinish{
		AttachId: uploadAttachID, UploadId: uploadID,
	}}}
	result := waitForUploadFrame(t, stream).GetUploadResult()
	if result == nil {
		t.Fatal("expected an upload result")
	}
	return result
}

func openSealedUploadOnlySealer(t *testing.T, stream *fakeTerminalStream, viewer *ecdh.PrivateKey, pub ed25519.PublicKey) *streamseal.FrameSealer {
	t.Helper()
	first := waitForFirstFrame(t, stream)
	keyMsg := first.GetSealedKey()
	if keyMsg == nil {
		t.Fatalf("expected sealed key first, got %T (%v)", first.GetMsg(), first)
	}
	key, err := streamseal.OpenAttachKey(
		viewer,
		pub,
		streamseal.AttachContext{DaemonID: "daemon", ViewerDeviceID: "viewer", AttachID: uploadAttachID, ChatID: "claude-1"},
		streamseal.SealedAttachKey{Box: keyMsg.Box, Signature: keyMsg.Signature},
	)
	if err != nil {
		t.Fatalf("open sealed attach key: %v", err)
	}
	sealer, err := streamseal.NewFrameSealer(key, streamseal.ViewerUploadToDaemon, uploadAttachID)
	if err != nil {
		t.Fatalf("new upload sealer: %v", err)
	}
	return sealer
}

func TestUploadOnlyAttach_Chat_AC294001_SealedHoldsTheFileForASend(t *testing.T) {
	t.Parallel()
	sender := &recordingChatSender{}
	mgr, dir := newRealManager(t, sender)
	h := newUploadHarness(t, mgr)
	viewer, pub, _ := setupSealedUploadClient(t, h, true)
	stop := runClient(t, h.client)
	defer stop()
	stream := waitForStream(t, h.opener)

	attachSealedUploadOnly(stream)
	sealer := openSealedUploadOnlySealer(t, stream, viewer, pub)
	result := uploadWholeSealed(t, stream, sealer, "up-1", []byte("sealed png bytes"))

	if !result.GetIsOk() {
		t.Fatalf("sealed upload failed: %q", result.GetErrorMessage())
	}
	if h.factory.get(uploadAttachID) != nil {
		t.Fatal("a sealed upload-only attach spawned a terminal attach")
	}
	if got := sender.sent(); len(got) != 0 {
		t.Fatalf("a deferred sealed upload reached the composer: %q", got)
	}
	paths, err := mgr.Attachments("claude-1", "user-alice", []string{"up-1"})
	if err != nil {
		t.Fatalf("the finished sealed upload does not resolve for its chat: %v", err)
	}
	if body, err := os.ReadFile(paths[0]); err != nil || string(body) != "sealed png bytes" {
		t.Fatalf("held file = %q, %v (dir %s)", body, err, dir)
	}

	stream.recv <- &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_Close{Close: &pb.TerminalCloseCommand{AttachId: uploadAttachID}}}
	waitForExit(t, stream)
	if _, err := mgr.Attachments("claude-1", "user-alice", []string{"up-1"}); err != nil {
		t.Fatalf("closing the sealed upload channel dropped a held file: %v", err)
	}
}

func TestUploadOnlyAttach_Chat_AC294001_SealedRefusesPlaintextChunk(t *testing.T) {
	t.Parallel()
	sender := &recordingChatSender{}
	mgr, dir := newRealManager(t, sender)
	h := newUploadHarness(t, mgr)
	viewer, pub, _ := setupSealedUploadClient(t, h, true)
	stop := runClient(t, h.client)
	defer stop()
	stream := waitForStream(t, h.opener)

	attachSealedUploadOnly(stream)
	_ = openSealedUploadOnlySealer(t, stream, viewer, pub)

	payload := []byte("plaintext secret")
	stream.recv <- &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_UploadStart{UploadStart: &pb.TerminalUploadStart{
		AttachId: uploadAttachID, UploadId: "up-plain", Filename: "shot.png", SizeBytes: uint64(len(payload)),
	}}}
	stream.recv <- &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_UploadChunk{UploadChunk: &pb.TerminalUploadChunk{
		AttachId: uploadAttachID, UploadId: "up-plain", Seq: 0, Data: payload,
	}}}

	frame := waitForUploadFrame(t, stream)
	if frame.GetUploadAck() != nil {
		t.Fatal("a plaintext chunk on a sealed upload-only attach was acknowledged")
	}
	result := frame.GetUploadResult()
	if result == nil || result.GetIsOk() || result.GetCanRetry() {
		t.Fatalf("plaintext chunk result = %+v, want permanent failure", result)
	}
	if mgr.InFlight() != 0 || dirBytes(t, dir) != 0 {
		t.Fatalf("rejected plaintext upload left state behind: in-flight=%d bytes=%d", mgr.InFlight(), dirBytes(t, dir))
	}
}

func TestUploadOnlyAttach_Chat_AC294001_SealedRefusesUnapprovedOrRevokedViewer(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		approved bool
		revoke   bool
	}{
		{name: "unapproved", approved: false, revoke: false},
		{name: "revoked", approved: true, revoke: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mgr, _ := newRealManager(t, &recordingChatSender{})
			h := newUploadHarness(t, mgr)
			_, _, approvals := setupSealedUploadClient(t, h, tc.approved)
			if tc.revoke {
				close(approvals.revoked)
			}
			stop := runClient(t, h.client)
			defer stop()
			stream := waitForStream(t, h.opener)

			attachSealedUploadOnly(stream)
			first := waitForFirstFrame(t, stream)
			exit := first.GetExited()
			if exit == nil || exit.GetReason() != viewerNotApproved {
				t.Fatalf("%s: first frame = %v, want exited with %q", tc.name, first, viewerNotApproved)
			}
			if h.client.lookupAttach(uploadAttachID) != nil {
				t.Fatalf("%s: refused sealed upload-only attach was registered", tc.name)
			}
		})
	}
	t.Run("revoked after open", func(t *testing.T) {
		t.Parallel()
		mgr, _ := newRealManager(t, &recordingChatSender{})
		h := newUploadHarness(t, mgr)
		viewer, pub, approvals := setupSealedUploadClient(t, h, true)
		stop := runClient(t, h.client)
		defer stop()
		stream := waitForStream(t, h.opener)

		attachSealedUploadOnly(stream)
		_ = openSealedUploadOnlySealer(t, stream, viewer, pub)
		close(approvals.revoked)
		if exit := waitForExit(t, stream); exit.GetReason() != viewerNotApproved {
			t.Fatalf("revoked after open: exit reason = %q, want %q", exit.GetReason(), viewerNotApproved)
		}
	})
}

func TestUploadOnlyAttach_SealedRefusedWithoutFullCloudControl(t *testing.T) {
	t.Parallel()
	for mode, reason := range map[config.CloudControlMode]string{
		config.CloudControlReadOnly: uploadOnlyReadOnlyReason,
		config.CloudControlSigned:   uploadOnlyReadOnlyReason,
		config.CloudControlPrivate:  terminalPrivateReason,
	} {
		t.Run(string(mode), func(t *testing.T) {
			t.Parallel()
			mgr, _ := newRealManager(t, &recordingChatSender{})
			h := newUploadHarness(t, mgr)
			h.client.cloudControl = fixedCloudControl(mode)
			_, _, _ = setupSealedUploadClient(t, h, true)
			stop := runClient(t, h.client)
			defer stop()
			stream := waitForStream(t, h.opener)

			attachSealedUploadOnly(stream)
			first := waitForFirstFrame(t, stream)
			exit := first.GetExited()
			if exit == nil || exit.GetReason() != reason {
				t.Fatalf("%s: first frame = %v, want exited with %q", mode, first, reason)
			}
		})
	}
}
