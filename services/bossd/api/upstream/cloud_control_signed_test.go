package upstream

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/clocktest"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/streamseal"
)

func TestSignedControl_Sessions_AC263301(t *testing.T) {
	for _, kind := range []string{"valid", "missing", "invalid", "expired", "wrong-daemon", "mismatch", "unknown", "replay"} {
		t.Run(kind, func(t *testing.T) {
			handler := &fakeCommandHandler{session: &pb.Session{Id: "s"}}
			c := newDispatcherClient(handler, nil, nil)
			c.cloudControl = fixedCloudControl(config.CloudControlMode("signed"))
			public, private := viewerCommandTestKeyPair(0x27)
			now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
			approvals := &viewerCommandApprovalStub{approvals: map[string]*domain.ViewerDeviceApproval{"viewer": {ViewerDeviceID: "viewer", SigningPublicKey: public}}}
			c.viewerCommands = NewViewerCommandVerifier(approvals, newViewerCommandNonceStub(), "daemon", clocktest.New(now))
			command := &pb.OrchestratorCommand{CommandId: "signed-control", Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "s"}}}
			signed := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "s"}}}
			daemon, at := "daemon", now
			if kind == "wrong-daemon" {
				daemon = "other"
			}
			if kind == "expired" {
				at = now.Add(-2 * streamseal.ViewerCommandMaxAge)
			}
			if kind == "mismatch" {
				signed.GetStop().SessionId = "other"
			}
			command = signTestViewerCommand(t, private, daemon, "viewer", bytes.Repeat([]byte{1}, streamseal.ViewerCommandNonceSize), at, signed, command)
			switch kind {
			case "missing":
				command.ViewerSignature = nil
			case "invalid":
				command.ViewerSignature.Signature = []byte("invalid")
			case "unknown":
				delete(approvals.approvals, "viewer")
			case "replay":
				if err := c.viewerCommands.Verify(t.Context(), command); err != nil {
					t.Fatal(err)
				}
			}
			result := c.dispatchCommand(t.Context(), command, nil).GetResult()
			if kind == "valid" {
				if !result.GetOk() || handler.stopCalls.Load() != 1 {
					t.Fatalf("verified command failed: %v", result)
				}
				return
			}
			if result.GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED || handler.stopCalls.Load() != 0 || !strings.Contains(result.GetError(), "approved viewer device") {
				t.Fatalf("refusal=%v calls=%d", result, handler.stopCalls.Load())
			}
		})
	}
}

func TestSignedObserveAndRefresh(t *testing.T) {
	handler := &fakeCommandHandler{}
	c := newDispatcherClient(handler, nil, nil)
	c.cloudControl = fixedCloudControl(config.CloudControlMode("signed"))
	out := make(chan *pb.DaemonEvent, 4)
	cmd := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_ListAccounts{ListAccounts: &pb.ListAgentAccountsCommand{ShouldRefresh: true}}}
	c.dispatchCommand(t.Context(), cmd, out)
	if result := recvEvent(t, out).GetResult(); !result.GetOk() || handler.listAccountsRefresh {
		t.Fatalf("observe=%v refresh=%v", result, handler.listAccountsRefresh)
	}
	public, private := viewerCommandTestKeyPair(0x29)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	c.viewerCommands = NewViewerCommandVerifier(&viewerCommandApprovalStub{approvals: map[string]*domain.ViewerDeviceApproval{"viewer": {SigningPublicKey: public}}}, newViewerCommandNonceStub(), "daemon", clocktest.New(now))
	signed := signTestViewerCommand(t, private, "daemon", "viewer", bytes.Repeat([]byte{2}, streamseal.ViewerCommandNonceSize), now, cmd, cmd)
	c.dispatchCommand(context.Background(), signed, out)
	if result := recvEvent(t, out).GetResult(); !result.GetOk() || !handler.listAccountsRefresh {
		t.Fatalf("signed observe=%v refresh=%v", result, handler.listAccountsRefresh)
	}
}

func TestSignedTerminalPlaintextAndNoWake(t *testing.T) {
	h := newTestHarness(t)
	h.client.cloudControl = fixedCloudControl(config.CloudControlSigned)
	out := make(chan *pb.TerminalServerMessage, 8)
	h.client.handleAttach(t.Context(), &pb.TerminalAttachCommand{AttachId: "plain", ChatId: "claude-1", Cols: 200, Rows: 100}, out)
	defer h.client.closeAllAttaches()
	cfg := h.factory.lastConfig()
	if !cfg.ReadOnly || !cfg.IgnoreSize || cfg.Cols != 0 || cfg.Rows != 0 {
		t.Fatalf("plaintext config=%+v", cfg)
	}
	a := h.factory.get("plain")
	h.client.handleClientMessage(t.Context(), &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_Input{Input: &pb.TerminalInputCommand{AttachId: "plain", Data: []byte("no")}}}, out, nil)
	if len(a.inputs) != 0 {
		t.Fatal("plaintext input delivered")
	}
	h.chats.rows["claude-1"] = chatRow{}
	h.client.handleAttach(t.Context(), &pb.TerminalAttachCommand{AttachId: "sleeping", ChatId: "claude-1"}, out)
	if got := (<-out).GetExited(); got.GetReason() != "cloud control is read-only; cannot wake chat" {
		t.Fatalf("wake refusal=%v", got)
	}
}

func TestSignedMachineFullRepoTrigger(t *testing.T) {
	c, handler, stores := targetClient()
	stores.objects[targetKey{"trigger", "a"}] = CommandTargetObject{RepoID: "a"}
	stores.objects[targetKey{"trigger", "b"}] = CommandTargetObject{RepoID: "b"}
	c.cloudControl = targetPolicy{machine: config.CloudControlSigned, repos: map[string]config.CloudControlMode{"a": config.CloudControlFull}}
	handler.launchResult = &pb.LaunchTriggerSessionResult{}
	out := make(chan *pb.DaemonEvent, 2)
	command := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_LaunchTriggerSession{LaunchTriggerSession: &pb.LaunchTriggerSessionCommand{RepoOriginUrl: "a"}}}
	if result := c.dispatchCommand(t.Context(), command, out); result != nil {
		t.Fatalf("full repo refused trigger: %v", result)
	}
	if result := recvEvent(t, out).GetResult(); !result.GetOk() {
		t.Fatalf("trigger result=%v", result)
	}
	command.GetLaunchTriggerSession().RepoOriginUrl = "b"
	if result := c.dispatchCommand(t.Context(), command, out).GetResult(); result.GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED {
		t.Fatalf("unsigned trigger accepted: %v", result)
	}
}

func TestSignedPerEntryControl(t *testing.T) {
	commands := map[string]func() *pb.OrchestratorCommand{
		"broadcast": func() *pb.OrchestratorCommand {
			return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Broadcast{Broadcast: &pb.BroadcastCommand{}}}
		},
		"empty-trash": func() *pb.OrchestratorCommand {
			return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_EmptyTrash{EmptyTrash: &pb.EmptyTrashCommand{}}}
		},
	}
	for name, command := range commands {
		for _, machine := range []config.CloudControlMode{config.CloudControlFull, config.CloudControlSigned} {
			for _, signature := range []string{"valid", "missing", "invalid", "replay"} {
				t.Run(name+"/"+string(machine)+"/"+signature, func(t *testing.T) {
					c, _, stores := targetClient()
					c.cloudControl = targetPolicy{machine: machine, repos: map[string]config.CloudControlMode{"a": config.CloudControlSigned, "b": config.CloudControlFull, "private": config.CloudControlPrivate, "read-only": config.CloudControlReadOnly}}
					stores.objects[targetKey{"repo", "private"}] = CommandTargetObject{RepoID: "private"}
					stores.objects[targetKey{"repo", "read-only"}] = CommandTargetObject{RepoID: "read-only"}
					public, private := viewerCommandTestKeyPair(0x31)
					now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
					c.viewerCommands = NewViewerCommandVerifier(&viewerCommandApprovalStub{approvals: map[string]*domain.ViewerDeviceApproval{"viewer": {SigningPublicKey: public}}}, newViewerCommandNonceStub(), "daemon", clocktest.New(now))
					cmd := command()
					if signature != "missing" {
						cmd = signTestViewerCommand(t, private, "daemon", "viewer", bytes.Repeat([]byte{3}, streamseal.ViewerCommandNonceSize), now, cmd, cmd)
					}
					if signature == "invalid" {
						cmd.ViewerSignature.Signature = []byte("invalid")
					}
					if signature == "replay" {
						if _, refusal := c.authorizeCommand(t.Context(), cmd); refusal != nil {
							t.Fatalf("first use refused: %v", refusal)
						}
					}
					ctx, refusal := c.authorizeCommand(t.Context(), cmd)
					if signature == "invalid" || signature == "replay" {
						if refusal.GetResult().GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED {
							t.Fatalf("invalid signed authority accepted: %v", refusal)
						}
						return
					}
					if refusal != nil {
						t.Fatalf("per-entry command refused: %v", refusal)
					}
					if got := domain.CloudRepoAllowed(ctx, "a"); got != (signature == "valid") {
						t.Fatalf("signed repository allowed=%v with %s signature", got, signature)
					}
					if !domain.CloudRepoAllowed(ctx, "b") {
						t.Fatal("full repository grant refused")
					}
					for _, repo := range []string{"private", "read-only", "unknown"} {
						if domain.CloudRepoAllowed(ctx, repo) {
							t.Fatalf("restricted repository %s allowed", repo)
						}
					}
				})
			}
		}
	}
}

func TestSignedControl_AttachmentSend_TerminalEncryption_AC290601(t *testing.T) {
	for _, kind := range []string{"valid", "owner-swapped", "owner-unsigned", "uploads-swapped"} {
		t.Run(kind, func(t *testing.T) {
			handler := &fakeCommandHandler{sendResult: &pb.SendChatMessageResponse{Delivered: true}}
			client := newDispatcherClient(handler, nil, nil)
			client.cloudControl = fixedCloudControl(config.CloudControlSigned)
			public, private := viewerCommandTestKeyPair(0x47)
			now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
			client.viewerCommands = NewViewerCommandVerifier(&viewerCommandApprovalStub{approvals: map[string]*domain.ViewerDeviceApproval{"viewer": {SigningPublicKey: public}}}, newViewerCommandNonceStub(), "daemon", clocktest.New(now))
			arm := func() *pb.OrchestratorCommand {
				return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_SendChatMessage{SendChatMessage: &pb.SendChatMessageCommand{AgentSessionId: "agent-1", AttachmentUploadIds: []string{"up-1", "up-2"}, ActingUserId: "user-1", Submit: true}}}
			}
			signed, relayed := arm(), arm()
			relayed.CommandId = "attachment-send"
			switch kind {
			case "owner-swapped":
				relayed.GetSendChatMessage().ActingUserId = "user-2"
			case "owner-unsigned":
				signed.GetSendChatMessage().ActingUserId = ""
			case "uploads-swapped":
				relayed.GetSendChatMessage().AttachmentUploadIds[0] = "swapped"
			}
			command := signTestViewerCommand(t, private, "daemon", "viewer", bytes.Repeat([]byte{1}, streamseal.ViewerCommandNonceSize), now, signed, relayed)
			out := make(chan *pb.DaemonEvent, 1)
			result := client.dispatchCommand(t.Context(), command, out)
			if kind == "valid" {
				if result != nil {
					t.Fatalf("unexpected synchronous result: %v", result)
				}
				if event := recvEvent(t, out).GetResult(); !event.GetOk() || !event.GetSendChatMessage().GetDelivered() {
					t.Fatalf("send failed: %v", event)
				}
				if handler.sendAgentID != "agent-1" || handler.sendAttachments.ActingUserID != "user-1" || !slices.Equal(handler.sendAttachments.UploadIDs, []string{"up-1", "up-2"}) {
					t.Fatalf("send fields: agent=%q attachments=%v", handler.sendAgentID, handler.sendAttachments)
				}
				return
			}
			if result.GetResult().GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED || !strings.Contains(result.GetResult().GetError(), "command mismatch") || handler.sendAgentID != "" {
				t.Fatalf("refusal=%v handler agent=%q", result, handler.sendAgentID)
			}
		})
	}
}
