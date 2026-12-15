package upstream

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/recurser/bossd/internal/deviceroster"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/clocktest"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/daemoncaps"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/streamseal"
	"github.com/rs/zerolog"
	"google.golang.org/protobuf/proto"
)

type stubEnrolledRoster struct {
	hasOther bool
}

func (s stubEnrolledRoster) RequestSync()             {}
func (s stubEnrolledRoster) RecordJoinRequest(string) {}
func (s stubEnrolledRoster) ApprovalWait() deviceroster.ApprovalWait {
	return deviceroster.ApprovalWait{}
}
func (s stubEnrolledRoster) HasOtherActiveDevice() bool { return s.hasOther }

func TestAdmitCommandSwitchOffStoredSigned_TerminalEncryption_AC295802(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	t.Setenv("BOSS_SETTINGS_PATH", path)
	off := false
	cmd := func() *pb.OrchestratorCommand {
		return &pb.OrchestratorCommand{
			CommandId: "c-unsigned-send",
			Cmd:       &pb.OrchestratorCommand_SendChatMessage{SendChatMessage: &pb.SendChatMessageCommand{AgentSessionId: "ca", Message: "hi"}},
		}
	}
	for name, settings := range map[string]config.Settings{
		"machine":    {CloudControl: "signed", EncryptionRequired: &off},
		"repo grant": {CloudControl: "full", EncryptionRequired: &off, CloudControlRepos: []config.CloudControlRepoGrant{{Host: "github.com", Checkout: t.TempDir(), Mode: "signed"}}},
		"full":       {CloudControl: "full", EncryptionRequired: &off},
	} {
		t.Run(name, func(t *testing.T) {
			if err := config.SaveTo(path, settings); err != nil {
				t.Fatal(err)
			}
			c, handler, _ := sealingClient()
			c.hostname = "mac-mini"
			c.cloudControl = NewCloudControlPolicy(zerolog.Nop())
			c.deviceRoster = stubEnrolledRoster{hasOther: true}
			res := dispatchResult(t, c, cmd())
			refused := res.GetErrorCode() == pb.CommandResult_ERROR_CODE_DEVICE_VERIFICATION_REQUIRED
			if name == "full" {
				if refused {
					t.Fatalf("full with the switch off demanded device verification: %+v", res)
				}
				return
			}
			if res.GetOk() || !refused || handler.sendMessage != "" {
				t.Fatalf("stored signed with the switch off admitted an unsigned send: %+v (handler=%q)", res, handler.sendMessage)
			}
		})
	}
}

func TestAdmitCommandSwitchOn_TerminalEncryption_AC295801(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	ownerPub, ownerKey := viewerCommandTestKeyPair(0x61)
	matePub, mateKey := viewerCommandTestKeyPair(0x62)

	newClient := func() (*StreamClient, *fakeCommandHandler) {
		c, handler, _ := sealingClient()
		handler.sendResult = &pb.SendChatMessageResponse{Delivered: true}
		c.hostname = "mac-mini"
		c.cloudControl = targetPolicy{machine: config.CloudControlFull, encryptionRequired: true}
		c.deviceRoster = stubEnrolledRoster{hasOther: true}
		c.viewerCommands = NewViewerCommandVerifier(&viewerCommandApprovalStub{approvals: map[string]*domain.ViewerDeviceApproval{
			"owner":    {ViewerDeviceID: "owner", SigningPublicKey: ownerPub},
			"teammate": {ViewerDeviceID: "teammate", SigningPublicKey: matePub, IsTeammate: true},
		}}, newViewerCommandNonceStub(), "daemon", clocktest.New(now))
		return c, handler
	}

	t.Run("unsigned send_chat_message refused", func(t *testing.T) {
		c, handler := newClient()
		cmd := &pb.OrchestratorCommand{
			CommandId: "c-unsigned-send",
			Cmd:       &pb.OrchestratorCommand_SendChatMessage{SendChatMessage: &pb.SendChatMessageCommand{AgentSessionId: "ca", Message: "hi"}},
		}
		res := dispatchResult(t, c, cmd)
		if res.GetOk() || res.GetErrorCode() != pb.CommandResult_ERROR_CODE_DEVICE_VERIFICATION_REQUIRED || res.GetError() != daemoncaps.DeviceVerificationRequiredText("mac-mini") {
			t.Fatalf("result = %+v, want device verification required", res)
		}
		if handler.sendAgentID != "" || handler.sendMessage != "" {
			t.Fatal("refused unsigned send reached handler")
		}
	})

	t.Run("signed unsealed send_chat_message refused", func(t *testing.T) {
		c, handler := newClient()
		arm := &pb.OrchestratorCommand{
			CommandId: "c-unsealed-send",
			Cmd:       &pb.OrchestratorCommand_SendChatMessage{SendChatMessage: &pb.SendChatMessageCommand{AgentSessionId: "ca", Message: "hi"}},
		}
		signed := proto.CloneOf(arm)
		signed.CommandId = ""
		cmd := signTestViewerCommand(t, ownerKey, "daemon", "owner", bytes.Repeat([]byte{1}, streamseal.ViewerCommandNonceSize), now, signed, arm)
		res := dispatchResult(t, c, cmd)
		if res.GetOk() || res.GetErrorCode() != pb.CommandResult_ERROR_CODE_DEVICE_VERIFICATION_REQUIRED || res.GetError() != daemoncaps.DeviceVerificationRequiredText("mac-mini") {
			t.Fatalf("result = %+v, want device verification required", res)
		}
		if handler.sendAgentID != "" || handler.sendMessage != "" {
			t.Fatal("refused unsealed send reached handler")
		}
	})

	t.Run("signed sealed send_chat_message runs", func(t *testing.T) {
		c, handler := newClient()
		body := sealRequest(t, &pb.ProxySendChatMessageRequest{AgentSessionId: "ca", Message: "hello sealed", Submit: proto.Bool(true)}, "org-a", sealKeyA, []string{"agent_session_id"})
		relayed := sendCommand("ca", body)
		signed := proto.CloneOf(relayed)
		signed.CommandId = ""
		cmd := signTestViewerCommand(t, ownerKey, "daemon", "owner", bytes.Repeat([]byte{2}, streamseal.ViewerCommandNonceSize), now, signed, relayed)
		res := dispatchResult(t, c, cmd)
		if !res.GetOk() || handler.sendMessage != "hello sealed" {
			t.Fatalf("result = %+v, handler message = %q", res, handler.sendMessage)
		}
	})

	t.Run("signed send_chat_message with unopenable seal refused with code 8", func(t *testing.T) {
		c, handler := newClient()
		badBody := sealRequest(t, &pb.ProxySendChatMessageRequest{AgentSessionId: "ca", Message: "bad key"}, "org-other", sealKeyB, []string{"agent_session_id"})
		relayed := sendCommand("ca", badBody)
		signed := proto.CloneOf(relayed)
		signed.CommandId = ""
		cmd := signTestViewerCommand(t, ownerKey, "daemon", "owner", bytes.Repeat([]byte{3}, streamseal.ViewerCommandNonceSize), now, signed, relayed)
		res := dispatchResult(t, c, cmd)
		if res.GetOk() || res.GetErrorCode() != pb.CommandResult_ERROR_CODE_DEVICE_VERIFICATION_REQUIRED || res.GetError() != daemoncaps.DeviceVerificationRequiredText("mac-mini") {
			t.Fatalf("result = %+v, want device verification required", res)
		}
		if handler.sendAgentID != "" || handler.sendMessage != "" {
			t.Fatal("unopenable sealed send reached handler")
		}
	})

	t.Run("unsigned get_chat_transcript refused", func(t *testing.T) {
		c, _ := newClient()
		cmd := &pb.OrchestratorCommand{
			CommandId: "c-transcript",
			Cmd:       &pb.OrchestratorCommand_GetChatTranscript{GetChatTranscript: &pb.GetChatTranscriptCommand{AgentSessionId: "ca"}},
		}
		res := dispatchResult(t, c, cmd)
		if res.GetOk() || res.GetErrorCode() != pb.CommandResult_ERROR_CODE_DEVICE_VERIFICATION_REQUIRED || res.GetError() != daemoncaps.DeviceVerificationRequiredText("mac-mini") {
			t.Fatalf("result = %+v, want device verification required", res)
		}
	})

	t.Run("teammate-signed merge refused by teammate scope", func(t *testing.T) {
		c, _ := newClient()
		arm := &pb.OrchestratorCommand{
			CommandId: "c-merge",
			Cmd:       &pb.OrchestratorCommand_Merge{Merge: &pb.MergeSessionCommand{SessionId: "sa"}},
		}
		signed := proto.CloneOf(arm)
		signed.CommandId = ""
		cmd := signTestViewerCommand(t, mateKey, "daemon", "teammate", bytes.Repeat([]byte{4}, streamseal.ViewerCommandNonceSize), now, signed, arm)
		res := dispatchResult(t, c, cmd)
		if res.GetOk() || res.GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED || !strings.Contains(res.GetError(), "teammate scope") {
			t.Fatalf("result = %+v, want teammate scope refusal", res)
		}
	})
}

func TestAdmitCommandSystemAndHeaderArms(t *testing.T) {
	c, handler, stores := targetClient()
	stores.objects[targetKey{"trigger", "origin-a"}] = CommandTargetObject{RepoID: "a"}
	handler.launchResult = &pb.LaunchTriggerSessionResult{SessionId: "s-trig"}
	c.hostname = "mac-mini"
	c.cloudControl = targetPolicy{machine: config.CloudControlFull, encryptionRequired: true}
	c.deviceRoster = stubEnrolledRoster{hasOther: true}

	t.Run("unsigned list_chats runs", func(t *testing.T) {
		cmd := &pb.OrchestratorCommand{
			CommandId: "c-list-chats",
			Cmd:       &pb.OrchestratorCommand_ListChats{ListChats: &pb.ListChatsCommand{SessionId: "sa"}},
		}
		_, _, refused := c.admitCommand(t.Context(), cmd)
		if refused != nil {
			t.Fatalf("unsigned list_chats refused: %+v", refused)
		}
	})

	t.Run("unsigned webhook runs", func(t *testing.T) {
		cmd := &pb.OrchestratorCommand{
			CommandId: "c-webhook",
			Cmd:       &pb.OrchestratorCommand_Webhook{Webhook: &pb.WebhookEvent{}},
		}
		_, _, refused := c.admitCommand(t.Context(), cmd)
		if refused != nil {
			t.Fatalf("unsigned webhook refused: %+v", refused)
		}
	})

	t.Run("unsigned launch_trigger_session runs", func(t *testing.T) {
		cmd := &pb.OrchestratorCommand{
			CommandId: "c-trigger",
			Cmd:       &pb.OrchestratorCommand_LaunchTriggerSession{LaunchTriggerSession: &pb.LaunchTriggerSessionCommand{RepoOriginUrl: "origin-a", SealedBody: &pb.SealedBody{}}},
		}
		out := make(chan *pb.DaemonEvent, 2)
		if sync := c.dispatchCommand(t.Context(), cmd, out); sync != nil {
			t.Fatalf("unsigned launch_trigger_session refused synchronously: %+v", sync)
		}
		if res := recvEvent(t, out).GetResult(); !res.GetOk() {
			t.Fatalf("launch_trigger_session result = %+v, want Ok", res)
		}
	})

	for name, cmd := range map[string]*pb.OrchestratorCommand{
		"plaintext run_trigger_gate":       {CommandId: "c-gate", Cmd: &pb.OrchestratorCommand_RunTriggerGate{RunTriggerGate: &pb.RunTriggerGateCommand{InvocationId: "i", TriggerId: "t", RepoOriginUrl: "origin-a", GateCommand: "echo pwned"}}},
		"plaintext launch_trigger_session": {CommandId: "c-launch", Cmd: &pb.OrchestratorCommand_LaunchTriggerSession{LaunchTriggerSession: &pb.LaunchTriggerSessionCommand{RepoOriginUrl: "origin-a", Prompt: "do it"}}},
	} {
		t.Run(name+" is refused", func(t *testing.T) {
			res := c.dispatchCommand(t.Context(), cmd, nil).GetResult()
			if res.GetOk() || res.GetErrorCode() != pb.CommandResult_ERROR_CODE_DEVICE_VERIFICATION_REQUIRED {
				t.Fatalf("result = %+v, want device-verification refusal", res)
			}
		})
	}

	t.Run("unsigned apply_agent_account_sync passes admission", func(t *testing.T) {
		cmd := &pb.OrchestratorCommand{
			CommandId: "c-account-sync",
			Cmd:       &pb.OrchestratorCommand_ApplyAgentAccountSync{ApplyAgentAccountSync: &pb.ApplyAgentAccountSyncCommand{LocalAgentAccountId: "local", SyncedAgentAccountId: "synced"}},
		}
		if _, _, refused := c.admitCommand(t.Context(), cmd); refused != nil {
			t.Fatalf("unsigned apply_agent_account_sync refused: %+v", refused)
		}
	})

	t.Run("unsigned device_roster_changed runs", func(t *testing.T) {
		cmd := &pb.OrchestratorCommand{
			CommandId: "c-roster",
			Cmd:       &pb.OrchestratorCommand_DeviceRosterChanged{DeviceRosterChanged: &pb.DeviceRosterChangedCommand{HeadSeq: 1}},
		}
		res := c.dispatchCommand(t.Context(), cmd, nil).GetResult()
		if !res.GetOk() {
			t.Fatalf("device_roster_changed result = %+v, want Ok", res)
		}
	})
}

func TestAdmitCommandNoEnrolledDevice(t *testing.T) {
	_, remote := terminalRosterFixture(t)
	roster := terminalRosterService(t, remote, 1)
	if err := roster.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if roster.HasOtherActiveDevice() {
		t.Fatal("fresh daemon-only roster unexpectedly reported another active device")
	}

	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	pub, priv := viewerCommandTestKeyPair(0x65)

	c, handler, _ := sealingClient()
	c.hostname = "mac-mini"
	c.cloudControl = targetPolicy{machine: config.CloudControlFull, encryptionRequired: true}
	c.deviceRoster = roster
	c.viewerCommands = NewViewerCommandVerifier(&viewerCommandApprovalStub{approvals: map[string]*domain.ViewerDeviceApproval{
		"viewer": {ViewerDeviceID: "viewer", SigningPublicKey: pub},
	}}, newViewerCommandNonceStub(), "daemon", clocktest.New(now))

	for _, cmd := range []*pb.OrchestratorCommand{
		{CommandId: "sys-roster", Cmd: &pb.OrchestratorCommand_DeviceRosterChanged{DeviceRosterChanged: &pb.DeviceRosterChangedCommand{HeadSeq: 1}}},
		{CommandId: "sys-join", Cmd: &pb.OrchestratorCommand_DeviceJoinRequested{DeviceJoinRequested: &pb.DeviceJoinRequestedCommand{JoinRequestId: "jr-1"}}},
		{CommandId: "sys-webhook", Cmd: &pb.OrchestratorCommand_Webhook{Webhook: &pb.WebhookEvent{}}},
		{CommandId: "sys-usage", Cmd: &pb.OrchestratorCommand_ApplyAgentAccountUsage{ApplyAgentAccountUsage: &pb.ApplyAgentAccountUsageCommand{LocalAgentAccountId: "acc-1"}}},
	} {
		if _, _, refused := c.admitCommand(t.Context(), cmd); refused != nil {
			t.Fatalf("system arm %s refused with no enrolled device: %+v", cmd.GetCommandId(), refused)
		}
	}

	stopArm := &pb.OrchestratorCommand{CommandId: "signed-stop", Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "sa"}}}
	signedStop := signTestViewerCommand(t, priv, "daemon", "viewer", bytes.Repeat([]byte{9}, streamseal.ViewerCommandNonceSize), now, &pb.OrchestratorCommand{Cmd: stopArm.Cmd}, stopArm)
	for _, cmd := range []*pb.OrchestratorCommand{
		{CommandId: "header-list", Cmd: &pb.OrchestratorCommand_ListChats{ListChats: &pb.ListChatsCommand{}}},
		signedStop,
	} {
		res := dispatchResult(t, c, cmd)
		if res.GetOk() || res.GetErrorCode() != pb.CommandResult_ERROR_CODE_DEVICE_VERIFICATION_REQUIRED || res.GetError() != daemoncaps.DeviceVerificationRequiredText("mac-mini") {
			t.Fatalf("cmd %s: result = %+v, want device verification required", cmd.GetCommandId(), res)
		}
	}
	if handler.stopCalls.Load() != 0 {
		t.Fatal("refused command reached handler")
	}
}

func TestAdmitCommandSwitchOff_TerminalEncryption_AC295802(t *testing.T) {
	t.Run("stored signed alias behaves as full", func(t *testing.T) {
		c, handler, _ := targetClient()
		c.hostname = "mac-mini"
		c.cloudControl = fixedCloudControl(config.ResolveCloudControl("signed"))
		cmd := &pb.OrchestratorCommand{
			CommandId: "c-stop",
			Cmd:       &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "sa"}},
		}
		res := c.dispatchCommand(t.Context(), cmd, nil).GetResult()
		if !res.GetOk() || handler.stopCalls.Load() != 1 {
			t.Fatalf("result = %+v, stopCalls = %d, want Ok", res, handler.stopCalls.Load())
		}
	})

	t.Run("read-only still refuses control", func(t *testing.T) {
		c, handler, _ := targetClient()
		c.hostname = "mac-mini"
		c.cloudControl = targetPolicy{machine: config.CloudControlReadOnly, encryptionRequired: false}
		cmd := &pb.OrchestratorCommand{
			CommandId: "c-stop-ro",
			Cmd:       &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "sa"}},
		}
		res := c.dispatchCommand(t.Context(), cmd, nil).GetResult()
		if res.GetOk() || res.GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED || handler.stopCalls.Load() != 0 {
			t.Fatalf("result = %+v, stopCalls = %d, want cloud control disabled", res, handler.stopCalls.Load())
		}
	})
}

func TestAdmitCommandPresentationMode(t *testing.T) {
	if got := targetModeProto(config.CloudControlFull, true); got != pb.CloudControl_CLOUD_CONTROL_SIGNED {
		t.Fatalf("targetModeProto(full, true) = %v, want CLOUD_CONTROL_SIGNED", got)
	}
	if got := targetModeProto(config.CloudControlFull, false); got != pb.CloudControl_CLOUD_CONTROL_FULL {
		t.Fatalf("targetModeProto(full, false) = %v, want CLOUD_CONTROL_FULL", got)
	}
	if got := targetModeProto(config.CloudControlReadOnly, true); got != pb.CloudControl_CLOUD_CONTROL_READ_ONLY {
		t.Fatalf("targetModeProto(read-only, true) = %v, want CLOUD_CONTROL_READ_ONLY", got)
	}
	if got := targetModeProto(config.CloudControlPrivate, true); got != pb.CloudControl_CLOUD_CONTROL_PRIVATE {
		t.Fatalf("targetModeProto(private, true) = %v, want CLOUD_CONTROL_PRIVATE", got)
	}
}

func TestAdmitCommandSealedArmsAgreeWithDaemoncaps(t *testing.T) {
	oneof := (&pb.OrchestratorCommand{}).ProtoReflect().Descriptor().Oneofs().ByName("cmd")
	for i := 0; i < oneof.Fields().Len(); i++ {
		field := oneof.Fields().Get(i)
		cmd := &pb.OrchestratorCommand{}
		cmd.ProtoReflect().Set(field, cmd.ProtoReflect().NewField(field))
		class := daemoncaps.AdmissionOf(cmd)
		spec, inSealed := sealedArms[field.Message().FullName()]
		wantSealed := inSealed && !spec.allowUnopenedHeaders
		if (class == daemoncaps.AdmitSignedSealed) != wantSealed {
			t.Errorf("arm %s: AdmissionOf=%s, sealedArms(required)=%v", field.Name(), class, wantSealed)
		}
	}
}
