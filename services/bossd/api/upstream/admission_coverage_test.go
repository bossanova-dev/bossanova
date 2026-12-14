package upstream

import (
	"crypto/ed25519"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/clocktest"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/daemoncaps"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/streamseal"
	"github.com/rs/zerolog"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

type (
	tripwireCommandHandler struct{ SessionCommandHandler }
	tripwireDaemonSettings struct{ DaemonSettingsHandler }
	tripwireTransfer       struct{ TransferHandler }
	tripwireWebhooks       struct{ WebhookCommandDispatcher }
	tripwireAttacher       struct{ SessionAttacher }
	tripwireCreator        struct{ SessionCreator }
	tripwireUsageRecorder  struct{ SharedUsageRecorder }
)

var admissionCoverageNow = time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

func admissionCoverageClient() (*StreamClient, ed25519.PrivateKey) {
	pub, priv := viewerCommandTestKeyPair(0x71)
	c := NewStreamClient(StreamClientConfig{
		Logger:          zerolog.Nop(),
		Hostname:        "mac-mini",
		CloudControl:    targetPolicy{machine: config.CloudControlFull, encryptionRequired: true},
		DeviceRoster:    stubEnrolledRoster{hasOther: true},
		TargetObjects:   &targetFixture{objects: map[targetKey]CommandTargetObject{{"repo", "a"}: {RepoID: "a"}}},
		CommandHandler:  tripwireCommandHandler{},
		DaemonSettings:  tripwireDaemonSettings{},
		TransferHandler: tripwireTransfer{},
		Webhooks:        tripwireWebhooks{},
		Attacher:        tripwireAttacher{},
		Creator:         tripwireCreator{},
		UsageRecorder:   tripwireUsageRecorder{},
		ViewerCommands: NewViewerCommandVerifier(&viewerCommandApprovalStub{approvals: map[string]*domain.ViewerDeviceApproval{
			"owner": {ViewerDeviceID: "owner", SigningPublicKey: pub},
		}}, newViewerCommandNonceStub(), "daemon", clocktest.New(admissionCoverageNow)),
	})
	return c, priv
}

func oneofArms(oneof protoreflect.OneofDescriptor) []protoreflect.FieldDescriptor {
	fields := oneof.Fields()
	arms := make([]protoreflect.FieldDescriptor, 0, fields.Len())
	for i := range fields.Len() {
		arms = append(arms, fields.Get(i))
	}
	return arms
}

type commandDispatch struct {
	event          *pb.DaemonEvent
	handlerReached any
	queued         int
}

func dispatchArm(t *testing.T, c *StreamClient, cmd *pb.OrchestratorCommand) (got commandDispatch) {
	t.Helper()
	outbound := make(chan *pb.DaemonEvent, 8)
	defer func() {
		got.handlerReached = recover()
		got.queued = len(outbound)
	}()
	got.event = c.dispatchCommand(t.Context(), cmd, outbound)
	return got
}

func (d commandDispatch) passedAdmission() bool {
	return d.handlerReached != nil || d.event == nil ||
		d.event.GetResult().GetErrorCode() != pb.CommandResult_ERROR_CODE_DEVICE_VERIFICATION_REQUIRED
}

func (d commandDispatch) refusedBeforeHandler(code pb.CommandResult_ErrorCode, reason string) bool {
	res := d.event.GetResult()
	return d.handlerReached == nil && d.queued == 0 && res != nil && !res.GetOk() &&
		res.GetErrorCode() == code && res.GetError() == reason
}

func commandRefusal(cmd *pb.OrchestratorCommand) (pb.CommandResult_ErrorCode, string) {
	if cmd.GetAttach() != nil {
		return pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED, sessionAttachEncryptionRequiredReason
	}
	return pb.CommandResult_ERROR_CODE_DEVICE_VERIFICATION_REQUIRED, daemoncaps.DeviceVerificationRequiredText("mac-mini")
}

func commandArm(field protoreflect.FieldDescriptor) *pb.OrchestratorCommand {
	cmd := &pb.OrchestratorCommand{CommandId: "c-" + string(field.Name())}
	m := cmd.ProtoReflect()
	m.Set(field, m.NewField(field))
	return cmd
}

func signCoverageCommand(t *testing.T, priv ed25519.PrivateKey, field protoreflect.FieldDescriptor, cmd *pb.OrchestratorCommand) *pb.OrchestratorCommand {
	t.Helper()
	nonce := make([]byte, streamseal.ViewerCommandNonceSize)
	binary.BigEndian.PutUint64(nonce, uint64(field.Number()))
	signed := proto.CloneOf(cmd)
	signed.CommandId = ""
	return signTestViewerCommand(t, priv, "daemon", "owner", nonce, admissionCoverageNow, signed, cmd)
}

func commandAdmissionMismatches(t *testing.T, classify func(*pb.OrchestratorCommand) daemoncaps.Admission) []string {
	t.Helper()
	var mismatches []string
	for _, field := range oneofArms((&pb.OrchestratorCommand{}).ProtoReflect().Descriptor().Oneofs().ByName("cmd")) {
		c, priv := admissionCoverageClient()
		cmd := commandArm(field)
		class := classify(cmd)
		code, reason := commandRefusal(cmd)
		unsigned := dispatchArm(t, c, cmd)
		admitted := (class == daemoncaps.AdmitSystem || class == daemoncaps.AdmitHeaderObserve) && !daemoncaps.RequiresSealedBody(cmd)
		switch {
		case admitted && !unsigned.passedAdmission():
			mismatches = append(mismatches, fmt.Sprintf("%s (%s): unsigned refused by admission: %v", field.Name(), class, unsigned.event.GetResult()))
		case !admitted && !unsigned.refusedBeforeHandler(code, reason):
			mismatches = append(mismatches, fmt.Sprintf("%s (%s): unsigned not refused before its handler: result=%v handler=%v queued=%d", field.Name(), class, unsigned.event.GetResult(), unsigned.handlerReached, unsigned.queued))
		}
		if class != daemoncaps.AdmitSignedSealed {
			continue
		}
		signed := dispatchArm(t, c, signCoverageCommand(t, priv, field, cmd))
		if !signed.refusedBeforeHandler(code, reason) {
			mismatches = append(mismatches, fmt.Sprintf("%s (%s): signed but unsealed not refused before its handler: result=%v handler=%v queued=%d", field.Name(), class, signed.event.GetResult(), signed.handlerReached, signed.queued))
		}
	}
	return mismatches
}

func TestEveryCommandArmPassesAdmission(t *testing.T) {
	if mismatches := commandAdmissionMismatches(t, daemoncaps.AdmissionOf); len(mismatches) != 0 {
		t.Fatalf("command arms that bypass admission:\n%s", strings.Join(mismatches, "\n"))
	}

	t.Run("session attach stream refused even when signed", func(t *testing.T) {
		c, priv := admissionCoverageClient()
		attach := oneofArms((&pb.OrchestratorCommand{}).ProtoReflect().Descriptor().Oneofs().ByName("cmd"))
		field := attach[slices.IndexFunc(attach, func(f protoreflect.FieldDescriptor) bool { return f.Name() == "attach" })]
		cmd := &pb.OrchestratorCommand{CommandId: "c-attach", Cmd: &pb.OrchestratorCommand_Attach{Attach: &pb.AttachSessionCommand{SessionId: "sa"}}}
		for name, sent := range map[string]*pb.OrchestratorCommand{"unsigned": cmd, "signed": signCoverageCommand(t, priv, field, cmd)} {
			got := dispatchArm(t, c, sent)
			if !got.refusedBeforeHandler(pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED, sessionAttachEncryptionRequiredReason) {
				t.Errorf("%s attach: result=%v handler=%v queued=%d, want stream refused", name, got.event.GetResult(), got.handlerReached, got.queued)
			}
		}
	})
}

func TestEveryCommandArmPassesAdmissionCatchesMisclassifiedArm(t *testing.T) {
	stopAsSystem := func(cmd *pb.OrchestratorCommand) daemoncaps.Admission {
		if cmd.GetStop() != nil {
			return daemoncaps.AdmitSystem
		}
		return daemoncaps.AdmissionOf(cmd)
	}
	mismatches := commandAdmissionMismatches(t, stopAsSystem)
	if len(mismatches) != 1 || !strings.HasPrefix(mismatches[0], "stop (system)") {
		t.Fatalf("misclassified stop arm reported as %v, want one stop mismatch", mismatches)
	}
}

type terminalArmHarness struct {
	*testHarness
	uploads *stubUploadManager
	sess    *terminalStreamSession
	out     chan *pb.TerminalServerMessage
}

func newTerminalArmHarness(t *testing.T) terminalArmHarness {
	t.Helper()
	uploads := &stubUploadManager{}
	h := newUploadHarness(t, uploads)
	policy := newEncryptionSwitchPolicy(config.CloudControlFull, false)
	h.client.cloudControl = policy
	sess := newTerminalStreamSession()
	h.client.handleClientMessage(t.Context(), &pb.TerminalClientMessage{
		Msg: &pb.TerminalClientMessage_Attach{Attach: &pb.TerminalAttachCommand{AttachId: "plain", ChatId: "claude-1"}},
	}, make(chan *pb.TerminalServerMessage, 8), sess)
	t.Cleanup(h.client.closeAllAttaches)
	if h.factory.get("plain") == nil {
		t.Fatal("plaintext attach with the switch off did not start")
	}
	policy.encryptionRequired.Store(true)
	return terminalArmHarness{testHarness: h, uploads: uploads, sess: sess, out: make(chan *pb.TerminalServerMessage, 16)}
}

func terminalArm(field protoreflect.FieldDescriptor) *pb.TerminalClientMessage {
	msg := &pb.TerminalClientMessage{}
	m := msg.ProtoReflect()
	arm := m.NewField(field).Message()
	values := map[protoreflect.Name]protoreflect.Value{
		"attach_id":  protoreflect.ValueOfString("plain"),
		"chat_id":    protoreflect.ValueOfString("claude-1"),
		"upload_id":  protoreflect.ValueOfString("u"),
		"filename":   protoreflect.ValueOfString("f.txt"),
		"data":       protoreflect.ValueOfBytes([]byte("x")),
		"size_bytes": protoreflect.ValueOfUint64(1),
		"cols":       protoreflect.ValueOfUint32(120),
		"rows":       protoreflect.ValueOfUint32(40),
	}
	if field.Name() == "attach" {
		values["attach_id"] = protoreflect.ValueOfString("fresh")
	}
	for name, value := range values {
		if f := arm.Descriptor().Fields().ByName(name); f != nil {
			arm.Set(f, value)
		}
	}
	m.Set(field, protoreflect.ValueOfMessage(arm))
	return msg
}

func (h terminalArmHarness) terminalEffects() []string {
	var effects []string
	plain := h.factory.get("plain")
	if plain.inputCount() != 0 {
		effects = append(effects, "input reached PTY")
	}
	plain.mu.Lock()
	resized := len(plain.resizes) != 0
	plain.mu.Unlock()
	if resized {
		effects = append(effects, "resize reached PTY")
	}
	if plain.closed.Load() {
		effects = append(effects, "attach closed")
	}
	if h.factory.configCount() != 1 {
		effects = append(effects, "new attach built")
	}
	h.uploads.mu.Lock()
	if len(h.uploads.startedChatIDs) != 0 || h.uploads.received != 0 || h.uploads.claimCalls != 0 {
		effects = append(effects, "upload store written")
	}
	h.uploads.mu.Unlock()
	select {
	case <-h.sess.readyCh:
		effects = append(effects, "stream ready")
	default:
	}
	for len(h.out) > 0 {
		msg := <-h.out
		switch {
		case msg.GetPong() != nil:
			effects = append(effects, "pong sent")
		case msg.GetExited().GetReason() == daemoncaps.DeviceVerificationRequiredReason:
			effects = append(effects, "exited "+msg.GetExited().GetAttachId())
		}
	}
	return effects
}

var systemTerminalEffects = map[protoreflect.Name]string{
	"ready": "stream ready",
	"ping":  "pong sent",
	"close": "attach closed",
}

func terminalAdmissionMismatches(t *testing.T, classify func(*pb.TerminalClientMessage) daemoncaps.Admission) []string {
	t.Helper()
	var mismatches []string
	for _, field := range oneofArms((&pb.TerminalClientMessage{}).ProtoReflect().Descriptor().Oneofs().ByName("msg")) {
		h := newTerminalArmHarness(t)
		msg := terminalArm(field)
		class := classify(msg)
		refused, reason := h.client.admitTerminalMessage(t.Context(), msg, h.client.lookupAttach("plain"))
		h.client.handleClientMessage(t.Context(), msg, h.out, h.sess)
		effects := h.terminalEffects()
		if class == daemoncaps.AdmitSystem {
			want, known := systemTerminalEffects[field.Name()]
			if refused || (known && !slices.Contains(effects, want)) || !known {
				mismatches = append(mismatches, fmt.Sprintf("%s (system): refused=%v %q, effects %v, want admitted with %q", field.Name(), refused, reason, effects, want))
			}
			continue
		}
		var allowed []string
		if field.Name() == "attach" {
			allowed = []string{"exited fresh"}
		}
		if !refused || reason != daemoncaps.DeviceVerificationRequiredReason || !slices.Equal(withoutRefusalTeardown(effects), allowed) {
			mismatches = append(mismatches, fmt.Sprintf("%s (%s): refused=%v %q, effects %v, want refused with only %v", field.Name(), class, refused, reason, effects, allowed))
		}
	}
	return mismatches
}

func withoutRefusalTeardown(effects []string) []string {
	return slices.DeleteFunc(slices.Clone(effects), func(e string) bool { return e == "attach closed" || e == "exited plain" })
}

func TestEveryTerminalMessagePassesAdmission(t *testing.T) {
	if mismatches := terminalAdmissionMismatches(t, daemoncaps.TerminalAdmissionOf); len(mismatches) != 0 {
		t.Fatalf("terminal messages that bypass admission:\n%s", strings.Join(mismatches, "\n"))
	}
}

func TestEveryTerminalMessagePassesAdmissionCatchesMisclassifiedArm(t *testing.T) {
	inputAsSystem := func(msg *pb.TerminalClientMessage) daemoncaps.Admission {
		if msg.GetInput() != nil {
			return daemoncaps.AdmitSystem
		}
		return daemoncaps.TerminalAdmissionOf(msg)
	}
	mismatches := terminalAdmissionMismatches(t, inputAsSystem)
	if len(mismatches) != 1 || !strings.HasPrefix(mismatches[0], "input (system)") {
		t.Fatalf("misclassified input arm reported as %v, want one input mismatch", mismatches)
	}
}
