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
	"github.com/rs/zerolog"
)

// terminalsPolicy is a fixed cloud control level with a switchable
// cloud_terminals setting.
type terminalsPolicy struct {
	fixedCloudControl
	terminals atomic.Value
}

func newTerminalsPolicy(mode config.CloudControlMode, terminals config.CloudTerminalsMode) *terminalsPolicy {
	p := &terminalsPolicy{fixedCloudControl: fixedCloudControl(mode)}
	p.terminals.Store(terminals)
	return p
}

func (p *terminalsPolicy) TerminalPolicy(ctx context.Context, id string) (config.CloudControlMode, config.CloudTerminalsMode) {
	mode, _ := p.RepoMode(ctx, id)
	return mode, p.terminals.Load().(config.CloudTerminalsMode)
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

func saveCloudTerminals(t *testing.T, path, raw string) {
	t.Helper()
	if err := config.SaveTo(path, config.Settings{CloudControl: "read-only", CloudTerminals: raw}); err != nil {
		t.Fatal(err)
	}
}

func TestCloudTerminals_TerminalEncryption_AC291901_ApprovedRefusesPlaintextAttach(t *testing.T) {
	for _, mode := range []config.CloudControlMode{config.CloudControlFull, config.CloudControlSigned, config.CloudControlReadOnly} {
		t.Run(string(mode), func(t *testing.T) {
			h := newTestHarness(t)
			h.client.cloudControl = newTerminalsPolicy(mode, config.CloudTerminalsApproved)
			out := attachPlain(h)
			defer h.client.closeAllAttaches()
			if exit := refusal(out); exit.GetReason() != terminalApprovedOnlyReason {
				t.Fatalf("plaintext attach under approved = %v, want the approved-devices refusal", exit)
			}
			if h.factory.lastConfig().AttachID != "" || h.client.lookupAttach("plain") != nil {
				t.Fatal("a refused plaintext attach spawned tmux")
			}
		})
	}
}

func TestCloudTerminals_TerminalEncryption_AC291901_PrivateKeepsItsOwnReason(t *testing.T) {
	h := newTestHarness(t)
	h.client.cloudControl = newTerminalsPolicy(config.CloudControlPrivate, config.CloudTerminalsApproved)
	out := attachPlain(h)
	defer h.client.closeAllAttaches()
	if exit := refusal(out); exit.GetReason() != terminalPrivateReason {
		t.Fatalf("private plaintext attach = %v, want the private refusal", exit)
	}
}

func TestCloudTerminals_TerminalEncryption_AC291901_AnyAllowsPlaintextAttach(t *testing.T) {
	h := newTestHarness(t)
	h.client.cloudControl = newTerminalsPolicy(config.CloudControlReadOnly, config.CloudTerminalsAny)
	out := attachPlain(h)
	defer h.client.closeAllAttaches()
	if len(out) != 0 || h.client.lookupAttach("plain") == nil || h.factory.get("plain") == nil {
		t.Fatalf("plaintext attach under any was refused: %d frames", len(out))
	}
}

func TestCloudTerminals_TerminalEncryption_AC291901_ApprovedAllowsSealedAttach(t *testing.T) {
	h := newTestHarness(t)
	h.client.cloudControl = newTerminalsPolicy(config.CloudControlFull, config.CloudTerminalsApproved)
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
		t.Fatal("approved refused a sealed attach from an approved viewer")
	}
	a := h.factory.get("sealed")
	a.output <- &pb.TerminalDataChunk{AttachId: "sealed", Data: []byte("sealed output")}
	if chunk := (<-out).GetData(); !chunk.GetIsSealed() {
		t.Fatalf("sealed attach output = %v, want a sealed chunk", chunk)
	}
	if state := h.client.lookupAttach("sealed"); state == nil || state.outputRefused.Load() {
		t.Fatal("approved closed a sealed attach")
	}
}

func TestCloudTerminals_TerminalEncryption_AC291901_ApprovedRefusesUploadOnlyAttach(t *testing.T) {
	t.Parallel()
	mgr, _ := newRealManager(t, &recordingChatSender{})
	h := newUploadHarness(t, mgr)
	h.client.cloudControl = newTerminalsPolicy(config.CloudControlFull, config.CloudTerminalsApproved)
	stop := runClient(t, h.client)
	defer stop()
	stream := waitForStream(t, h.opener)
	attachUploadOnly(stream)
	if exit := waitForExit(t, stream); exit.GetReason() != terminalApprovedOnlyReason {
		t.Fatalf("upload-only attach under approved = %q, want the approved-devices refusal", exit.GetReason())
	}
}

func TestCloudTerminals_Chat_AC294002_ApprovedAllowsSealedUploadOnlyAttach(t *testing.T) {
	t.Parallel()
	sender := &recordingChatSender{}
	mgr, dir := newRealManager(t, sender)
	h := newUploadHarness(t, mgr)
	h.client.cloudControl = newTerminalsPolicy(config.CloudControlFull, config.CloudTerminalsApproved)
	viewer, pub, _ := setupSealedUploadClient(t, h, true)
	stop := runClient(t, h.client)
	defer stop()
	stream := waitForStream(t, h.opener)

	attachSealedUploadOnly(stream)
	sealer := openSealedUploadOnlySealer(t, stream, viewer, pub)
	result := uploadWholeSealed(t, stream, sealer, "up-approved", []byte("approved sealed bytes"))
	if !result.GetIsOk() {
		t.Fatalf("sealed upload-only attach under approved failed: %q", result.GetErrorMessage())
	}
	if h.factory.get(uploadAttachID) != nil {
		t.Fatal("sealed upload-only attach under approved spawned a terminal attach")
	}
	paths, err := mgr.Attachments("claude-1", "user-alice", []string{"up-approved"})
	if err != nil {
		t.Fatalf("held file does not resolve: %v", err)
	}
	if body, err := os.ReadFile(paths[0]); err != nil || string(body) != "approved sealed bytes" {
		t.Fatalf("held file = %q, %v (dir %s)", body, err, dir)
	}
}

// The local policy re-reads settings.json on the idle recheck, so a switch to
// approved closes an open plaintext attach within one interval.
func TestCloudTerminals_TerminalEncryption_AC291901_SwitchClosesOpenPlaintextAttach(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "settings.json")
		t.Setenv("BOSS_SETTINGS_PATH", path)
		saveCloudTerminals(t, path, "")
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
			t.Fatal("plaintext attach under any did not start")
		}
		clock.Advance(time.Second)
		synctest.Wait()
		if attach.closed.Load() || len(out) != 0 {
			t.Fatal("an unchanged setting closed the attach")
		}

		saveCloudTerminals(t, path, string(config.CloudTerminalsApproved))
		clock.Advance(time.Second)
		synctest.Wait()
		if !attach.closed.Load() || h.client.lookupOutputAttach("viewer") != nil {
			t.Fatal("plaintext attach stayed open one recheck after the switch to approved")
		}
		if exit := (<-out).GetExited(); exit.GetAttachId() != "viewer" || exit.GetReason() != terminalApprovedOnlyReason {
			t.Fatalf("switch exit = %v, want the approved-devices reason", exit)
		}
	})
}

func TestCloudTerminals_TerminalEncryption_AC291901_UnrecognisedValueActsAsApproved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	t.Setenv("BOSS_SETTINGS_PATH", path)
	saveCloudTerminals(t, path, "anyone")
	h := newTestHarness(t)
	h.client.cloudControl = NewCloudControlPolicy(zerolog.Nop())
	out := attachPlain(h)
	defer h.client.closeAllAttaches()
	if exit := refusal(out); exit.GetReason() != terminalApprovedOnlyReason {
		t.Fatalf("plaintext attach under an unrecognised value = %v, want the approved-devices refusal", exit)
	}
}

func TestCloudTerminals_MissingPolicyRefusesPlaintextAttach(t *testing.T) {
	h := newTestHarness(t)
	h.client.cloudControl = nil
	out := attachPlain(h)
	defer h.client.closeAllAttaches()
	if exit := refusal(out); exit.GetReason() != terminalApprovedOnlyReason {
		t.Fatalf("plaintext attach without a policy = %v, want the approved-devices refusal", exit)
	}
	if h.client.lookupAttach("plain") != nil {
		t.Fatal("a refused plaintext attach was registered")
	}
}

// uploadPolicyHarness opens a full-control plaintext attach "a" over a
// switchable cloud_terminals setting, with a real upload manager staging into
// dir.
func uploadPolicyHarness(t *testing.T) (*testHarness, *terminalsPolicy, *recordingChatSender, string) {
	t.Helper()
	sender := &recordingChatSender{}
	manager, dir := newRealManager(t, sender)
	t.Cleanup(manager.CancelAll)
	h := newUploadHarness(t, manager)
	policy := newTerminalsPolicy(config.CloudControlFull, config.CloudTerminalsAny)
	h.client.cloudControl = policy
	h.client.attaches["a"] = &activeAttach{id: "a", repoID: "a", chatID: "claude-1", attach: newFakeAttach("a")}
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

func TestCloudTerminals_SwitchToApprovedRefusesTheFinishOfAnOpenUpload(t *testing.T) {
	h, policy, sender, dir := uploadPolicyHarness(t)
	out := make(chan *pb.TerminalServerMessage, 8)
	h.client.handleUploadStart(t.Context(), &pb.TerminalUploadStart{AttachId: "a", UploadId: "u", Filename: "file.txt", SizeBytes: 1}, out)
	h.client.handleUploadChunk(t.Context(), &pb.TerminalUploadChunk{AttachId: "a", UploadId: "u", Data: []byte("x")}, out)
	if ack := (<-out).GetUploadAck(); ack.GetBytesReceived() != 1 {
		t.Fatalf("chunk under full and any = %v, want an ack", ack)
	}
	policy.terminals.Store(config.CloudTerminalsApproved)
	sess := newTerminalStreamSession()
	h.client.handleUploadFinish(t.Context(), &pb.TerminalUploadFinish{AttachId: "a", UploadId: "u"}, out, sess)
	sess.uploadWG.Wait()
	if result := (<-out).GetUploadResult(); result.GetIsOk() || result.GetUploadId() != "u" {
		t.Fatalf("finish after the switch to approved = %v, want a refusal", result)
	}
	if got := sender.sent(); len(got) != 0 {
		t.Fatalf("a closed attach delivered %v to the chat", got)
	}
	if n := stagedFiles(t, dir); n != 0 {
		t.Fatalf("%d staged files retained after the refusal", n)
	}
}

func TestCloudTerminals_SwitchToApprovedRefusesNewUploadsAndDropsChunks(t *testing.T) {
	h, policy, _, dir := uploadPolicyHarness(t)
	out := make(chan *pb.TerminalServerMessage, 8)
	h.client.handleUploadStart(t.Context(), &pb.TerminalUploadStart{AttachId: "a", UploadId: "open", Filename: "file.txt", SizeBytes: 2}, out)
	policy.terminals.Store(config.CloudTerminalsApproved)
	h.client.handleUploadStart(t.Context(), &pb.TerminalUploadStart{AttachId: "a", UploadId: "u", Filename: "file.txt", SizeBytes: 1}, out)
	if result := (<-out).GetUploadResult(); result.GetIsOk() || result.GetUploadId() != "u" {
		t.Fatalf("upload_start after the switch to approved = %v, want a refusal", result)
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
