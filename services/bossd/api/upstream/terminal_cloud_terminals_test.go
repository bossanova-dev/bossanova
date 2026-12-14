package upstream

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/daemoncaps"
	"github.com/rs/zerolog"
)

// encryptionSwitchPolicy is a fixed cloud control level with a switchable
// encryption_required setting.
type encryptionSwitchPolicy struct {
	fixedCloudControl
	encryptionRequired atomic.Bool
}

func newEncryptionSwitchPolicy(mode config.CloudControlMode, encRequired bool) *encryptionSwitchPolicy {
	p := &encryptionSwitchPolicy{fixedCloudControl: fixedCloudControl(mode)}
	p.encryptionRequired.Store(encRequired)
	return p
}

func (p *encryptionSwitchPolicy) EncryptionRequired() bool {
	return p.encryptionRequired.Load()
}

func (p *encryptionSwitchPolicy) TerminalPolicy(ctx context.Context, id string) (config.CloudControlMode, bool) {
	mode, _ := p.RepoMode(ctx, id)
	return mode, p.encryptionRequired.Load()
}

// attachPlain asks for a plaintext attach with id "plain".
func attachPlain(h *testHarness) <-chan *pb.TerminalServerMessage {
	out := make(chan *pb.TerminalServerMessage, 8)
	h.client.handleAttach(context.Background(), &pb.TerminalAttachCommand{AttachId: "plain", ChatId: "claude-1"}, out)
	return out
}

// refusal is the exit frame a synchronous handleAttach left on out, or nil
// when it accepted the attach.
func refusal(out <-chan *pb.TerminalServerMessage) *pb.TerminalAttachExited {
	select {
	case msg := <-out:
		return msg.GetExited()
	default:
		return nil
	}
}

func saveEncryptionRequired(t *testing.T, path, mode string, encRequired bool) {
	t.Helper()
	s := config.Settings{CloudControl: mode}
	config.SetEncryptionRequired(&s, encRequired)
	if err := config.SaveTo(path, s); err != nil {
		t.Fatal(err)
	}
}

func TestTerminalEncryptionSwitch_TerminalEncryption_AC291901_SwitchOnRefusesPlaintextAttach(t *testing.T) {
	for _, mode := range []config.CloudControlMode{config.CloudControlFull, config.CloudControlReadOnly, config.CloudControlPrivate} {
		t.Run(string(mode), func(t *testing.T) {
			h := newTestHarness(t)
			h.client.cloudControl = newEncryptionSwitchPolicy(mode, true)
			out := attachPlain(h)
			defer h.client.closeAllAttaches()
			if exit := refusal(out); exit.GetReason() != daemoncaps.DeviceVerificationRequiredReason {
				t.Fatalf("plaintext attach with switch on = %v, want %q", exit, daemoncaps.DeviceVerificationRequiredReason)
			}
			if h.factory.lastConfig().AttachID != "" || h.client.lookupAttach("plain") != nil {
				t.Fatal("a refused plaintext attach spawned tmux")
			}
		})
	}
}

func TestTerminalEncryptionSwitch_TerminalEncryption_AC291901_SwitchOffPrivateKeepsItsOwnReason(t *testing.T) {
	h := newTestHarness(t)
	h.client.cloudControl = newEncryptionSwitchPolicy(config.CloudControlPrivate, false)
	out := attachPlain(h)
	defer h.client.closeAllAttaches()
	if exit := refusal(out); exit.GetReason() != terminalPrivateReason {
		t.Fatalf("private plaintext attach = %v, want the private refusal", exit)
	}
}

func TestTerminalEncryptionSwitch_TerminalEncryption_AC291901_SwitchOffAllowsPlaintextAttach(t *testing.T) {
	h := newTestHarness(t)
	h.client.cloudControl = newEncryptionSwitchPolicy(config.CloudControlReadOnly, false)
	out := attachPlain(h)
	defer h.client.closeAllAttaches()
	if len(out) != 0 || h.client.lookupAttach("plain") == nil || h.factory.get("plain") == nil {
		t.Fatalf("plaintext attach with switch off was refused: %d frames", len(out))
	}
}

func TestTerminalEncryptionSwitch_TerminalEncryption_AC291901_SwitchOnAllowsSealedAttach(t *testing.T) {
	h := newTestHarness(t)
	h.client.cloudControl = newEncryptionSwitchPolicy(config.CloudControlFull, true)
	viewer, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, identity, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	h.client.sealing = TerminalSealingConfig{DaemonID: "daemon", IdentityKey: identity, Approvals: &terminalViewerApprovals{public: viewer.PublicKey().Bytes(), revoked: make(chan struct{})}}
	out := make(chan *pb.TerminalServerMessage, 8)
	h.client.handleAttach(context.Background(), &pb.TerminalAttachCommand{AttachId: "sealed", ChatId: "claude-1", ViewerDeviceId: "viewer"}, out)
	defer h.client.closeAllAttaches()
	if key := (<-out).GetSealedKey(); key == nil {
		t.Fatal("switch on refused a sealed attach from an approved viewer")
	}
	a := h.factory.get("sealed")
	a.output <- &pb.TerminalDataChunk{AttachId: "sealed", Data: []byte("sealed output")}
	if chunk := (<-out).GetData(); !chunk.GetIsSealed() {
		t.Fatalf("sealed attach output = %v, want a sealed chunk", chunk)
	}
	if state := h.client.lookupAttach("sealed"); state == nil || state.outputRefused.Load() {
		t.Fatal("switch on closed a sealed attach")
	}
}

func TestTerminalEncryptionSwitch_TerminalEncryption_AC291901_SwitchOnRefusesUploadOnlyAttach(t *testing.T) {
	t.Parallel()
	mgr, _ := newRealManager(t, &recordingChatSender{})
	h := newUploadHarness(t, mgr)
	h.client.cloudControl = newEncryptionSwitchPolicy(config.CloudControlFull, true)
	stop := runClient(t, h.client)
	defer stop()
	stream := waitForStream(t, h.opener)
	attachUploadOnly(stream)
	if exit := waitForExit(t, stream); exit.GetReason() != daemoncaps.DeviceVerificationRequiredReason {
		t.Fatalf("upload-only attach with switch on = %q, want %q", exit.GetReason(), daemoncaps.DeviceVerificationRequiredReason)
	}
}

func TestTerminalEncryptionSwitch_Chat_AC294002_SwitchOnAllowsSealedUploadOnlyAttach(t *testing.T) {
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
	result := uploadWholeSealed(t, stream, sealer, "up-approved", []byte("approved sealed bytes"))
	if !result.GetIsOk() {
		t.Fatalf("sealed upload-only attach with switch on failed: %q", result.GetErrorMessage())
	}
	if h.factory.get(uploadAttachID) != nil {
		t.Fatal("sealed upload-only attach with switch on spawned a terminal attach")
	}
	paths, err := mgr.Attachments("claude-1", "user-alice", []string{"up-approved"})
	if err != nil {
		t.Fatalf("held file does not resolve: %v", err)
	}
	if body, err := os.ReadFile(paths[0]); err != nil || string(body) != "approved sealed bytes" {
		t.Fatalf("held file = %q, %v (dir %s)", body, err, dir)
	}
}

// The local policy re-reads settings.json on the idle recheck, so turning
// encryption_required on closes an open plaintext attach within one interval.
func TestTerminalEncryptionSwitch_TerminalEncryption_AC291901_SwitchClosesOpenPlaintextAttach(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "settings.json")
		t.Setenv("BOSS_SETTINGS_PATH", path)
		saveEncryptionRequired(t, path, "read-only", false)
		h := newTestHarness(t)
		clock := newFakeClock()
		h.client.clock = clock
		h.client.cloudControl = NewCloudControlPolicy(zerolog.Nop())
		out := make(chan *pb.TerminalServerMessage, 8)
		h.client.handleClientMessage(t.Context(), &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_Attach{
			Attach: &pb.TerminalAttachCommand{AttachId: "viewer", ChatId: "claude-1"},
		}}, out, newTerminalStreamSession())
		defer h.client.closeAllAttaches()
		attach := h.factory.attaches["viewer"]
		if attach == nil {
			t.Fatal("plaintext attach with switch off did not start")
		}
		clock.Advance(time.Second)
		synctest.Wait()
		if attach.closed.Load() || len(out) != 0 {
			t.Fatal("an unchanged setting closed the attach")
		}

		saveEncryptionRequired(t, path, "read-only", true)
		clock.Advance(time.Second)
		synctest.Wait()
		if !attach.closed.Load() || h.client.lookupOutputAttach("viewer") != nil {
			t.Fatal("plaintext attach stayed open one recheck after encryption_required turned on")
		}
		if exit := (<-out).GetExited(); exit.GetAttachId() != "viewer" || exit.GetReason() != daemoncaps.DeviceVerificationRequiredReason {
			t.Fatalf("switch exit = %v, want %q", exit, daemoncaps.DeviceVerificationRequiredReason)
		}
	})
}

func TestTerminalEncryptionSwitch_UnreadableSettingsFailsClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	t.Setenv("BOSS_SETTINGS_PATH", path)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newTestHarness(t)
	h.client.cloudControl = NewCloudControlPolicy(zerolog.Nop())
	out := attachPlain(h)
	defer h.client.closeAllAttaches()
	if exit := refusal(out); exit.GetReason() != daemoncaps.DeviceVerificationRequiredReason {
		t.Fatalf("plaintext attach with unreadable settings = %v, want %q", exit, daemoncaps.DeviceVerificationRequiredReason)
	}
}

func TestTerminalEncryptionSwitch_MissingPolicyRefusesPlaintextAttach(t *testing.T) {
	h := newTestHarness(t)
	h.client.cloudControl = nil
	out := attachPlain(h)
	defer h.client.closeAllAttaches()
	if exit := refusal(out); exit.GetReason() != daemoncaps.DeviceVerificationRequiredReason {
		t.Fatalf("plaintext attach without a policy = %v, want %q", exit, daemoncaps.DeviceVerificationRequiredReason)
	}
	if h.client.lookupAttach("plain") != nil {
		t.Fatal("a refused plaintext attach was registered")
	}
}

// uploadPolicyHarness opens a full-control plaintext attach "a" over a
// switchable encryption_required setting, with a real upload manager staging
// into dir.
func uploadPolicyHarness(t *testing.T) (*testHarness, *encryptionSwitchPolicy, *recordingChatSender, string) {
	t.Helper()
	sender := &recordingChatSender{}
	manager, dir := newRealManager(t, sender)
	t.Cleanup(manager.CancelAll)
	h := newUploadHarness(t, manager)
	policy := newEncryptionSwitchPolicy(config.CloudControlFull, false)
	h.client.cloudControl = policy
	h.client.attaches["a"] = &activeAttach{id: "a", repoID: "a", chatID: "claude-1", writable: true, attach: newFakeAttach("a")}
	return h, policy, sender, dir
}

func stagedFiles(t *testing.T, dir string) int {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

func TestTerminalEncryptionSwitch_SwitchOnRefusesTheFinishOfAnOpenUpload(t *testing.T) {
	h, policy, sender, dir := uploadPolicyHarness(t)
	out := make(chan *pb.TerminalServerMessage, 8)
	h.client.handleUploadStart(t.Context(), &pb.TerminalUploadStart{AttachId: "a", UploadId: "u", Filename: "file.txt", SizeBytes: 1}, out)
	h.client.handleUploadChunk(t.Context(), &pb.TerminalUploadChunk{AttachId: "a", UploadId: "u", Data: []byte("x")}, out)
	if ack := (<-out).GetUploadAck(); ack.GetBytesReceived() != 1 {
		t.Fatalf("chunk with switch off = %v, want an ack", ack)
	}
	policy.encryptionRequired.Store(true)
	sess := newTerminalStreamSession()
	h.client.handleUploadFinish(t.Context(), &pb.TerminalUploadFinish{AttachId: "a", UploadId: "u"}, out, sess)
	sess.uploadWG.Wait()
	if result := (<-out).GetUploadResult(); result.GetIsOk() || result.GetUploadId() != "u" || result.GetErrorMessage() != daemoncaps.DeviceVerificationRequiredReason {
		t.Fatalf("finish after encryption_required turned on = %v, want %q", result, daemoncaps.DeviceVerificationRequiredReason)
	}
	if got := sender.sent(); len(got) != 0 {
		t.Fatalf("a closed attach delivered %v to the chat", got)
	}
	if n := stagedFiles(t, dir); n != 0 {
		t.Fatalf("%d staged files retained after the refusal", n)
	}
}

func TestTerminalEncryptionSwitch_SwitchOnRefusesNewUploadsAndDropsChunks(t *testing.T) {
	h, policy, _, dir := uploadPolicyHarness(t)
	out := make(chan *pb.TerminalServerMessage, 8)
	h.client.handleUploadStart(t.Context(), &pb.TerminalUploadStart{AttachId: "a", UploadId: "open", Filename: "file.txt", SizeBytes: 2}, out)
	policy.encryptionRequired.Store(true)
	h.client.handleUploadStart(t.Context(), &pb.TerminalUploadStart{AttachId: "a", UploadId: "u", Filename: "file.txt", SizeBytes: 1}, out)
	if result := (<-out).GetUploadResult(); result.GetIsOk() || result.GetUploadId() != "u" || result.GetErrorMessage() != daemoncaps.DeviceVerificationRequiredReason {
		t.Fatalf("upload_start after encryption_required turned on = %v, want %q", result, daemoncaps.DeviceVerificationRequiredReason)
	}
	h.client.handleUploadChunk(t.Context(), &pb.TerminalUploadChunk{AttachId: "a", UploadId: "open", Data: []byte("x")}, out)
	if len(out) != 0 {
		t.Fatalf("chunk for a policy-closed attach produced %d frames, want none", len(out))
	}
	h.client.handleUploadChunk(t.Context(), &pb.TerminalUploadChunk{AttachId: "ghost", UploadId: "open", Data: []byte("x")}, out)
	if len(out) != 1 {
		t.Fatalf("chunk for an unknown attach produced %d frames, want 1", len(out))
	}
	result := (<-out).GetUploadResult()
	if result == nil || result.GetIsOk() || !result.GetCanRetry() || result.GetAttachId() != "ghost" || result.GetUploadId() != "open" || result.GetErrorMessage() != "upload: unknown attach" {
		t.Fatalf("chunk for an unknown attach = %+v, want retryable upload: unknown attach", result)
	}
	if n := stagedFiles(t, dir); n != 0 {
		t.Fatalf("%d staged files retained for the dropped upload", n)
	}
}
