package upstream

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/daemoncaps"
	"github.com/recurser/bossd/internal/streamseal"
	"github.com/rs/zerolog"
)

func setupApprovedTerminalSealing(t *testing.T, h *testHarness) (*ecdh.PrivateKey, ed25519.PublicKey, *terminalViewerApprovals) {
	t.Helper()
	viewer, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub, identity, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	approvals := &terminalViewerApprovals{public: viewer.PublicKey().Bytes(), revoked: make(chan struct{})}
	h.client.sealing = TerminalSealingConfig{DaemonID: "daemon", IdentityKey: identity, Approvals: approvals}
	return viewer, pub, approvals
}

func TestAdmitTerminalAttach_TerminalEncryption_AC296301(t *testing.T) {
	t.Run("switch on without viewer device exits with fixed reason", func(t *testing.T) {
		for _, mode := range []config.CloudControlMode{config.CloudControlFull, config.CloudControlReadOnly, config.CloudControlPrivate} {
			t.Run(string(mode), func(t *testing.T) {
				h := newTestHarness(t)
				h.client.cloudControl = newEncryptionSwitchPolicy(mode, true)
				out := make(chan *pb.TerminalServerMessage, 8)
				h.client.handleClientMessage(t.Context(), &pb.TerminalClientMessage{
					Msg: &pb.TerminalClientMessage_Attach{Attach: &pb.TerminalAttachCommand{AttachId: "plain", ChatId: "claude-1"}},
				}, out, newTerminalStreamSession())
				defer h.client.closeAllAttaches()

				exit := refusal(out)
				if exit == nil || exit.GetAttachId() != "plain" || exit.GetReason() != daemoncaps.DeviceVerificationRequiredReason {
					t.Fatalf("attach refusal = %+v, want %q", exit, daemoncaps.DeviceVerificationRequiredReason)
				}
				if h.factory.configCount() != 0 || h.client.lookupAttach("plain") != nil {
					t.Fatal("refused attach spawned or registered a terminal")
				}
			})
		}
	})

	t.Run("switch on with unapproved or revoked device or missing sealing exits with fixed reason", func(t *testing.T) {
		for _, kind := range []string{"unapproved", "revoked", "unavailable"} {
			t.Run(kind, func(t *testing.T) {
				h := newTestHarness(t)
				h.client.cloudControl = newEncryptionSwitchPolicy(config.CloudControlFull, true)
				if kind != "unavailable" {
					_, _, approvals := setupApprovedTerminalSealing(t, h)
					if kind == "unapproved" {
						approvals.public = nil
					}
					if kind == "revoked" {
						close(approvals.revoked)
					}
				}
				out := make(chan *pb.TerminalServerMessage, 8)
				h.client.handleClientMessage(t.Context(), &pb.TerminalClientMessage{
					Msg: &pb.TerminalClientMessage_Attach{Attach: &pb.TerminalAttachCommand{AttachId: "att", ChatId: "claude-1", ViewerDeviceId: "viewer"}},
				}, out, newTerminalStreamSession())
				defer h.client.closeAllAttaches()

				exit := refusal(out)
				if exit == nil || exit.GetReason() != daemoncaps.DeviceVerificationRequiredReason {
					t.Fatalf("%s: attach refusal = %+v, want %q", kind, exit, daemoncaps.DeviceVerificationRequiredReason)
				}
				if h.factory.configCount() != 0 || h.client.lookupAttach("att") != nil {
					t.Fatalf("%s: refused attach spawned or registered a terminal", kind)
				}
			})
		}
	})

	t.Run("switch on with approved device seals attach", func(t *testing.T) {
		h := newTestHarness(t)
		h.client.cloudControl = newEncryptionSwitchPolicy(config.CloudControlFull, true)
		viewer, pub, _ := setupApprovedTerminalSealing(t, h)
		out := make(chan *pb.TerminalServerMessage, 8)
		h.client.handleClientMessage(t.Context(), &pb.TerminalClientMessage{
			Msg: &pb.TerminalClientMessage_Attach{Attach: &pb.TerminalAttachCommand{AttachId: "sealed", ChatId: "claude-1", ViewerDeviceId: "viewer"}},
		}, out, newTerminalStreamSession())
		defer h.client.closeAllAttaches()

		sealedKey := (<-out).GetSealedKey()
		if sealedKey == nil {
			t.Fatal("approved viewer attach did not publish sealed key")
		}
		key, err := streamseal.OpenAttachKey(viewer, pub, streamseal.AttachContext{
			DaemonID: "daemon", ViewerDeviceID: "viewer", AttachID: "sealed", ChatID: "claude-1",
		}, streamseal.SealedAttachKey{Box: sealedKey.Box, Signature: sealedKey.Signature})
		if err != nil {
			t.Fatalf("open sealed key: %v", err)
		}
		h.factory.get("sealed").output <- &pb.TerminalDataChunk{AttachId: "sealed", Data: []byte("hello sealed")}
		chunk := (<-out).GetData()
		if chunk == nil || !chunk.GetIsSealed() {
			t.Fatalf("expected sealed output chunk, got %+v", chunk)
		}
		opener, err := streamseal.NewFrameOpener(key, streamseal.DaemonToViewer, "sealed")
		if err != nil {
			t.Fatal(err)
		}
		plain, err := opener.Open(chunk.FrameCounter, chunk.Data)
		if err != nil || string(plain) != "hello sealed" {
			t.Fatalf("opened output = %q, %v", plain, err)
		}
	})

	t.Run("system messages admitted while switch is on and unknown arm refused", func(t *testing.T) {
		h := newTestHarness(t)
		h.client.cloudControl = newEncryptionSwitchPolicy(config.CloudControlFull, true)
		for name, msg := range map[string]*pb.TerminalClientMessage{
			"ready": {Msg: &pb.TerminalClientMessage_Ready{Ready: &pb.TerminalReady{}}},
			"ping":  {Msg: &pb.TerminalClientMessage_Ping{Ping: &pb.TerminalPing{Seq: 7}}},
			"close": {Msg: &pb.TerminalClientMessage_Close{Close: &pb.TerminalCloseCommand{AttachId: "none"}}},
		} {
			if refused, reason := h.client.admitTerminalMessage(t.Context(), msg, nil); refused || reason != "" {
				t.Fatalf("system message %s refused: %v %q", name, refused, reason)
			}
		}
		if refused, reason := h.client.admitTerminalMessage(t.Context(), &pb.TerminalClientMessage{}, nil); !refused || reason != daemoncaps.DeviceVerificationRequiredReason {
			t.Fatalf("unset terminal message = (%v, %q), want refused with %q", refused, reason, daemoncaps.DeviceVerificationRequiredReason)
		}
	})

	t.Run("switch off preserves private, read-only and full rules", func(t *testing.T) {
		for _, tc := range []struct {
			mode        config.CloudControlMode
			wantRefused bool
			wantReason  string
		}{
			{config.CloudControlPrivate, true, terminalPrivateReason},
			{config.CloudControlReadOnly, false, ""},
			{config.CloudControlFull, false, ""},
		} {
			t.Run(string(tc.mode), func(t *testing.T) {
				h := newTestHarness(t)
				h.client.cloudControl = newEncryptionSwitchPolicy(tc.mode, false)
				out := make(chan *pb.TerminalServerMessage, 8)
				h.client.handleClientMessage(t.Context(), &pb.TerminalClientMessage{
					Msg: &pb.TerminalClientMessage_Attach{Attach: &pb.TerminalAttachCommand{AttachId: "plain", ChatId: "claude-1"}},
				}, out, newTerminalStreamSession())
				defer h.client.closeAllAttaches()

				exit := refusal(out)
				if tc.wantRefused {
					if exit == nil || exit.GetReason() != tc.wantReason {
						t.Fatalf("mode %s refusal = %+v, want %q", tc.mode, exit, tc.wantReason)
					}
					return
				}
				if exit != nil || h.client.lookupAttach("plain") == nil {
					t.Fatalf("mode %s unexpectedly refused: %+v", tc.mode, exit)
				}
			})
		}
	})
}

func TestAdmitTerminalFrames_TerminalEncryption_AC296301(t *testing.T) {
	t.Run("switch on drops and logs unsealed input once and closes sealed attach", func(t *testing.T) {
		h := newTestHarness(t)
		var logs bytes.Buffer
		h.client.logger = zerolog.New(&logs)
		h.client.cloudControl = newEncryptionSwitchPolicy(config.CloudControlFull, true)
		viewer, pub, _ := setupApprovedTerminalSealing(t, h)
		out := make(chan *pb.TerminalServerMessage, 8)
		sess := newTerminalStreamSession()
		h.client.handleClientMessage(t.Context(), &pb.TerminalClientMessage{
			Msg: &pb.TerminalClientMessage_Attach{Attach: &pb.TerminalAttachCommand{AttachId: "sealed", ChatId: "claude-1", ViewerDeviceId: "viewer"}},
		}, out, sess)
		defer h.client.closeAllAttaches()
		sealedKey := (<-out).GetSealedKey()
		key, err := streamseal.OpenAttachKey(viewer, pub, streamseal.AttachContext{
			DaemonID: "daemon", ViewerDeviceID: "viewer", AttachID: "sealed", ChatID: "claude-1",
		}, streamseal.SealedAttachKey{Box: sealedKey.Box, Signature: sealedKey.Signature})
		if err != nil {
			t.Fatal(err)
		}

		sealer, err := streamseal.NewFrameSealer(key, streamseal.ViewerToDaemon, "sealed")
		if err != nil {
			t.Fatal(err)
		}
		counter, ct, err := sealer.Seal([]byte("ok"))
		if err != nil {
			t.Fatal(err)
		}
		h.client.handleClientMessage(t.Context(), &pb.TerminalClientMessage{
			Msg: &pb.TerminalClientMessage_Input{Input: &pb.TerminalInputCommand{AttachId: "sealed", Data: ct, IsSealed: true, FrameCounter: counter}},
		}, out, sess)
		if got := string(h.factory.get("sealed").lastInput()); got != "ok" {
			t.Fatalf("sealed input = %q, want ok", got)
		}

		state := h.client.lookupAttach("sealed")
		unsealed := &pb.TerminalClientMessage{
			Msg: &pb.TerminalClientMessage_Input{Input: &pb.TerminalInputCommand{AttachId: "sealed", Data: []byte("plaintext")}},
		}
		h.client.handleClientMessage(t.Context(), unsealed, out, sess)
		h.client.handleClientMessage(t.Context(), unsealed, out, sess)

		exit := (<-out).GetExited()
		if exit == nil || exit.GetAttachId() != "sealed" || exit.GetReason() != daemoncaps.DeviceVerificationRequiredReason {
			t.Fatalf("unsealed input exit = %+v, want %q", exit, daemoncaps.DeviceVerificationRequiredReason)
		}
		<-state.done
		if h.factory.get("sealed").inputCount() != 1 {
			t.Fatalf("unsealed input reached PTY: count=%d", h.factory.get("sealed").inputCount())
		}
		if n := bytes.Count(logs.Bytes(), []byte("cloud terminal input refused")); n != 1 {
			t.Fatalf("unsealed input logged %d times, want 1 (%s)", n, logs.String())
		}
	})

	t.Run("switch on refuses resize on unsealed attach and closes it", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newTestHarness(t)
			policy := newEncryptionSwitchPolicy(config.CloudControlFull, false)
			h.client.cloudControl = policy
			out := make(chan *pb.TerminalServerMessage, 8)
			sess := newTerminalStreamSession()
			h.client.handleClientMessage(t.Context(), &pb.TerminalClientMessage{
				Msg: &pb.TerminalClientMessage_Attach{Attach: &pb.TerminalAttachCommand{AttachId: "plain", ChatId: "claude-1"}},
			}, out, sess)
			defer h.client.closeAllAttaches()

			policy.encryptionRequired.Store(true)
			h.client.handleClientMessage(t.Context(), &pb.TerminalClientMessage{
				Msg: &pb.TerminalClientMessage_Resize{Resize: &pb.TerminalResizeCommand{AttachId: "plain", Cols: 120, Rows: 40}},
			}, out, sess)
			synctest.Wait()

			attach := h.factory.get("plain")
			if len(attach.resizes) != 0 {
				t.Fatalf("unsealed resize reached PTY: %+v", attach.resizes)
			}
			if !attach.closed.Load() {
				t.Fatal("unsealed attach was not closed after resize under switch on")
			}
			exit := (<-out).GetExited()
			if exit == nil || exit.GetReason() != daemoncaps.DeviceVerificationRequiredReason {
				t.Fatalf("resize refusal exit = %+v, want %q", exit, daemoncaps.DeviceVerificationRequiredReason)
			}
		})
	})

	t.Run("switch on admits resize on sealed attach in full mode", func(t *testing.T) {
		h := newTestHarness(t)
		h.client.cloudControl = newEncryptionSwitchPolicy(config.CloudControlFull, true)
		setupApprovedTerminalSealing(t, h)
		out := make(chan *pb.TerminalServerMessage, 8)
		sess := newTerminalStreamSession()
		h.client.handleClientMessage(t.Context(), &pb.TerminalClientMessage{
			Msg: &pb.TerminalClientMessage_Attach{Attach: &pb.TerminalAttachCommand{AttachId: "sealed", ChatId: "claude-1", ViewerDeviceId: "viewer"}},
		}, out, sess)
		defer h.client.closeAllAttaches()
		<-out

		h.client.handleClientMessage(t.Context(), &pb.TerminalClientMessage{
			Msg: &pb.TerminalClientMessage_Resize{Resize: &pb.TerminalResizeCommand{AttachId: "sealed", Cols: 120, Rows: 40}},
		}, out, sess)
		if got := h.factory.get("sealed").resizes; len(got) != 1 || got[0] != [2]uint32{120, 40} {
			t.Fatalf("sealed resize = %+v, want [120 40]", got)
		}
	})

	t.Run("switch on refuses upload frames on unsealed attach and closes it", func(t *testing.T) {
		for _, kind := range []string{"start", "chunk", "finish"} {
			t.Run(kind, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					mgr, dir := newRealManager(t, &recordingChatSender{})
					t.Cleanup(mgr.CancelAll)
					h := newUploadHarness(t, mgr)
					policy := newEncryptionSwitchPolicy(config.CloudControlFull, false)
					h.client.cloudControl = policy
					out := make(chan *pb.TerminalServerMessage, 8)
					sess := newTerminalStreamSession()
					h.client.handleClientMessage(t.Context(), &pb.TerminalClientMessage{
						Msg: &pb.TerminalClientMessage_Attach{Attach: &pb.TerminalAttachCommand{AttachId: "plain", ChatId: "claude-1"}},
					}, out, sess)
					defer h.client.closeAllAttaches()
					h.client.handleClientMessage(t.Context(), &pb.TerminalClientMessage{
						Msg: &pb.TerminalClientMessage_UploadStart{UploadStart: &pb.TerminalUploadStart{AttachId: "plain", UploadId: "u", Filename: "f.txt", SizeBytes: 1}},
					}, out, sess)

					policy.encryptionRequired.Store(true)
					var frame *pb.TerminalClientMessage
					switch kind {
					case "start":
						frame = &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_UploadStart{UploadStart: &pb.TerminalUploadStart{AttachId: "plain", UploadId: "u2", Filename: "f.txt", SizeBytes: 1}}}
					case "chunk":
						frame = &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_UploadChunk{UploadChunk: &pb.TerminalUploadChunk{AttachId: "plain", UploadId: "u", Data: []byte("x")}}}
					case "finish":
						frame = &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_UploadFinish{UploadFinish: &pb.TerminalUploadFinish{AttachId: "plain", UploadId: "u"}}}
					}
					h.client.handleClientMessage(t.Context(), frame, out, sess)
					synctest.Wait()

					var gotResult *pb.TerminalUploadResult
					var gotExit *pb.TerminalAttachExited
					for len(out) > 0 {
						msg := <-out
						if r := msg.GetUploadResult(); r != nil {
							gotResult = r
						}
						if e := msg.GetExited(); e != nil {
							gotExit = e
						}
					}
					if gotResult == nil || gotResult.GetIsOk() || gotResult.GetErrorMessage() != daemoncaps.DeviceVerificationRequiredReason {
						t.Fatalf("%s: upload result = %+v, want %q", kind, gotResult, daemoncaps.DeviceVerificationRequiredReason)
					}
					if gotExit == nil || gotExit.GetReason() != daemoncaps.DeviceVerificationRequiredReason {
						t.Fatalf("%s: attach exit = %+v, want %q", kind, gotExit, daemoncaps.DeviceVerificationRequiredReason)
					}
					if n := stagedFiles(t, dir); n != 0 {
						t.Fatalf("%s: %d staged files left on disk", kind, n)
					}
				})
			})
		}
	})

	t.Run("switch on refuses unsealed output chunk and closes attach with fixed reason", func(t *testing.T) {
		for _, sealedAttach := range []bool{false, true} {
			name := "plaintext-attach"
			if sealedAttach {
				name = "sealed-attach"
			}
			t.Run(name, func(t *testing.T) {
				h := newTestHarness(t)
				h.client.cloudControl = newEncryptionSwitchPolicy(config.CloudControlFull, true)
				state := &activeAttach{id: "a", repoID: "fixture", outputStopped: make(chan struct{})}
				if sealedAttach {
					state.seal = &terminalSeal{revoked: make(chan struct{}), failed: make(chan struct{})}
				}
				h.client.attaches["a"] = state

				out := make(chan *pb.TerminalServerMessage, 4)
				out <- &pb.TerminalServerMessage{Msg: &pb.TerminalServerMessage_Data{Data: &pb.TerminalDataChunk{AttachId: "a", Data: []byte("unsealed leak"), IsSealed: false}}}
				out <- &pb.TerminalServerMessage{Msg: &pb.TerminalServerMessage_Exited{Exited: &pb.TerminalAttachExited{AttachId: "a", ExitCode: 0}}}
				close(out)

				stream := newFakeTerminalStream()
				h.client.runWriter(t.Context(), stream, out)

				if len(stream.sent) != 1 {
					t.Fatalf("writer sent %d frames, want only the refused exit", len(stream.sent))
				}
				exit := (<-stream.sent).GetExited()
				if exit == nil || exit.GetAttachId() != "a" || exit.GetReason() != daemoncaps.DeviceVerificationRequiredReason {
					t.Fatalf("writer exit = %+v, want %q", exit, daemoncaps.DeviceVerificationRequiredReason)
				}
				if !state.outputRefused.Load() {
					t.Fatal("unsealed output did not mark output refused")
				}
			})
		}
	})
}

func TestTerminalSwitchTurnsOnClosesPlaintextAttach_TerminalEncryption_AC296301(t *testing.T) {
	for _, mode := range []string{"full", "read-only"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "settings.json")
				t.Setenv("BOSS_SETTINGS_PATH", path)
				saveEncryptionRequired(t, path, mode, false)

				h := newTestHarness(t)
				clock := newFakeClock()
				h.client.clock = clock
				h.client.cloudControl = NewCloudControlPolicy(zerolog.Nop())

				out := make(chan *pb.TerminalServerMessage, 8)
				h.client.handleClientMessage(t.Context(), &pb.TerminalClientMessage{
					Msg: &pb.TerminalClientMessage_Attach{Attach: &pb.TerminalAttachCommand{AttachId: "plain", ChatId: "claude-1"}},
				}, out, newTerminalStreamSession())
				defer h.client.closeAllAttaches()

				attach := h.factory.get("plain")
				if attach == nil {
					t.Fatal("plaintext attach with switch off did not start")
				}
				clock.Advance(terminalCloudControlRecheckInterval)
				synctest.Wait()
				if attach.closed.Load() || len(out) != 0 {
					t.Fatal("unchanged switch-off setting closed plaintext attach")
				}

				saveEncryptionRequired(t, path, mode, true)
				clock.Advance(terminalCloudControlRecheckInterval)
				synctest.Wait()

				if !attach.closed.Load() || h.client.lookupOutputAttach("plain") != nil {
					t.Fatal("plaintext attach stayed open after encryption_required turned on")
				}
				exit := (<-out).GetExited()
				if exit == nil || exit.GetAttachId() != "plain" || exit.GetReason() != daemoncaps.DeviceVerificationRequiredReason {
					t.Fatalf("switch-on exit = %+v, want %q", exit, daemoncaps.DeviceVerificationRequiredReason)
				}
			})
		})
	}
}

func TestUploadOnlyAttachSealed_TerminalEncryption_AC296302(t *testing.T) {
	t.Parallel()

	t.Run("switch on refuses upload-only attach without viewer device", func(t *testing.T) {
		t.Parallel()
		mgr, _ := newRealManager(t, &recordingChatSender{})
		h := newUploadHarness(t, mgr)
		h.client.cloudControl = newEncryptionSwitchPolicy(config.CloudControlFull, true)
		stop := runClient(t, h.client)
		defer stop()
		stream := waitForStream(t, h.opener)

		attachUploadOnly(stream)
		if exit := waitForExit(t, stream); exit.GetReason() != daemoncaps.DeviceVerificationRequiredReason {
			t.Fatalf("exit reason = %q, want %q", exit.GetReason(), daemoncaps.DeviceVerificationRequiredReason)
		}
	})

	t.Run("switch on refuses upload-only attach with unapproved viewer device", func(t *testing.T) {
		t.Parallel()
		mgr, _ := newRealManager(t, &recordingChatSender{})
		h := newUploadHarness(t, mgr)
		h.client.cloudControl = newEncryptionSwitchPolicy(config.CloudControlFull, true)
		setupSealedUploadClient(t, h, false)
		stop := runClient(t, h.client)
		defer stop()
		stream := waitForStream(t, h.opener)

		attachSealedUploadOnly(stream)
		if exit := waitForExit(t, stream); exit.GetReason() != daemoncaps.DeviceVerificationRequiredReason {
			t.Fatalf("exit reason = %q, want %q", exit.GetReason(), daemoncaps.DeviceVerificationRequiredReason)
		}
	})

	t.Run("switch on seals upload-only attach for approved device and rejects plaintext chunks", func(t *testing.T) {
		t.Parallel()
		sender := &recordingChatSender{}
		mgr, dir := newRealManager(t, sender)
		h := newUploadHarness(t, mgr)
		h.client.cloudControl = newEncryptionSwitchPolicy(config.CloudControlFull, true)
		viewer, pub, _ := setupSealedUploadClient(t, h, true)
		stop := runClient(t, h.client)
		defer stop()
		stream := waitForStream(t, h.opener)

		attachSealedUploadOnly(stream)
		sealer := openSealedUploadOnlySealer(t, stream, viewer, pub)
		result := uploadWholeSealed(t, stream, sealer, "up-sealed", []byte("sealed upload body"))
		if !result.GetIsOk() {
			t.Fatalf("sealed upload failed: %q", result.GetErrorMessage())
		}
		paths, err := mgr.Attachments("claude-1", "user-alice", []string{"up-sealed"})
		if err != nil {
			t.Fatalf("held attachment lookup: %v", err)
		}
		if body, err := os.ReadFile(paths[0]); err != nil || string(body) != "sealed upload body" {
			t.Fatalf("held file = %q, %v (dir %s)", body, err, dir)
		}

		stream.recv <- &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_UploadStart{UploadStart: &pb.TerminalUploadStart{
			AttachId: uploadAttachID, UploadId: "up-plain", Filename: "bad.bin", SizeBytes: 5,
		}}}
		stream.recv <- &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_UploadChunk{UploadChunk: &pb.TerminalUploadChunk{
			AttachId: uploadAttachID, UploadId: "up-plain", Seq: 0, Data: []byte("plain"),
		}}}
		badRes := waitForUploadFrame(t, stream).GetUploadResult()
		if badRes == nil || badRes.GetIsOk() || badRes.GetCanRetry() {
			t.Fatalf("plaintext chunk result = %+v, want permanent failure", badRes)
		}
		if mgr.InFlight() != 0 {
			t.Fatalf("in-flight uploads = %d, want 0", mgr.InFlight())
		}
	})
}
