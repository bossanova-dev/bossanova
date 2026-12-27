package upstream

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
)

type withdrawingHandler struct {
	answeringHandler
	asked *pb.WithdrawHeldReplyRequest
}

func (h *withdrawingHandler) WithdrawHeldReply(_ context.Context, req *connect.Request[pb.WithdrawHeldReplyRequest]) (*connect.Response[pb.WithdrawHeldReplyResponse], error) {
	h.asked = req.Msg
	return connect.NewResponse(&pb.WithdrawHeldReplyResponse{IsWithdrawn: true, Reply: heldReplyFixture()}), nil
}

func heldReplyFixture() *pb.HeldReply {
	return &pb.HeldReply{
		Id: "held-1", AgentSessionId: "ca", State: pb.HeldReplyState_HELD_REPLY_STATE_WAITING, Text: "secret words", Reason: "The agent is waiting on a prompt in its terminal",
		Attachments: []*pb.HeldReplyAttachment{{UploadId: "up-1", Name: "secret.png"}},
	}
}

func expectHeldReplyHidden(t *testing.T, reply *pb.HeldReply) {
	t.Helper()
	if reply.GetId() != "held-1" || reply.GetText() != "" || reply.GetReason() != "" {
		t.Fatalf("held reply left the machine readable or without its id: %v", reply)
	}
	for _, file := range reply.GetAttachments() {
		if file.GetName() != "" {
			t.Fatalf("held reply left the machine with a file name: %v", reply)
		}
	}
}

func TestWithdrawHeldReply_SealsTheReply_Chat_AC534610(t *testing.T) {
	c, handler, _ := sealingClient()
	withdrawing := &withdrawingHandler{answeringHandler: answeringHandler{fakeCommandHandler: handler}}
	c.commandHandler = withdrawing
	result := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "w", Cmd: &pb.OrchestratorCommand_WithdrawHeldReply{WithdrawHeldReply: &pb.WithdrawHeldReplyCommand{
		SessionId: "sa", AgentSessionId: "ca", HeldReplyId: "held-1",
	}}})
	if got := withdrawing.asked; got.GetSessionId() != "sa" || got.GetAgentSessionId() != "ca" || got.GetHeldReplyId() != "held-1" {
		t.Fatalf("daemon was asked %v (result %v)", got, result)
	}
	reply := result.GetWithdrawHeldReply().GetReply()
	if !result.GetWithdrawHeldReply().GetIsWithdrawn() || reply.GetSealedBody() == nil {
		t.Fatalf("result = %v, want a sealed withdrawn reply", result)
	}
	expectHeldReplyHidden(t, reply)
	if got := openResult(t, reply, heldReplyIdentityFields); got.GetText() != "secret words" || got.GetReason() == "" || len(got.GetAttachments()) != 1 || got.GetAttachments()[0].GetName() != "secret.png" || got.GetAttachments()[0].GetUploadId() != "up-1" {
		t.Fatalf("opened reply = %v", got)
	}
}

func TestWithdrawHeldReply_NeedsASession_Chat_AC534610(t *testing.T) {
	c, handler, _ := sealingClient()
	withdrawing := &withdrawingHandler{answeringHandler: answeringHandler{fakeCommandHandler: handler}}
	c.commandHandler = withdrawing
	result := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "w", Cmd: &pb.OrchestratorCommand_WithdrawHeldReply{WithdrawHeldReply: &pb.WithdrawHeldReplyCommand{AgentSessionId: "ca", HeldReplyId: "held-1"}}})
	if result.GetOk() || withdrawing.asked != nil {
		t.Fatalf("result = %v, daemon was asked %v; want a refusal", result, withdrawing.asked)
	}
}

func TestHeldRepliesOnATranscriptAreSealed_Chat_AC534610(t *testing.T) {
	c, handler, _ := sealingClient()
	handler.transcript = &pb.GetChatTranscriptResponse{HeldReplies: []*pb.HeldReply{heldReplyFixture()}, CanHoldReplies: true}
	transcript := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "tr", Cmd: &pb.OrchestratorCommand_GetChatTranscript{GetChatTranscript: &pb.GetChatTranscriptCommand{SessionId: "sa", AgentSessionId: "ca"}}}).GetGetChatTranscript()
	if len(transcript.GetHeldReplies()) != 0 || transcript.GetSealedBody() == nil {
		t.Fatalf("transcript = %v, want its held replies sealed", transcript)
	}
	if !transcript.GetCanHoldReplies() {
		t.Fatal("bosso cannot read that the daemon can hold replies")
	}
	if got := openResult(t, transcript, transcriptIdentityFields); len(got.GetHeldReplies()) != 1 || got.GetHeldReplies()[0].GetText() != "secret words" {
		t.Fatalf("opened transcript = %v", got)
	}
}

func TestPrivateRepositoryKeepsHeldRepliesHome_Chat_AC534610(t *testing.T) {
	c, _, _ := sealingClient()
	c.cloudControl = fixedCloudControl("private")
	redactor := c.newCloudRedactor()
	redactor.scope = []string{"a"}
	reply := heldReplyFixture()
	redactor.redactForCloud(t.Context(), reply)
	expectHeldReplyHidden(t, reply)
	transcript := &pb.GetChatTranscriptResponse{HeldReplies: []*pb.HeldReply{heldReplyFixture()}, CanHoldReplies: true}
	redactor.redactForCloud(t.Context(), transcript)
	if reply.GetSealedBody() != nil || len(transcript.GetHeldReplies()) != 0 || transcript.GetSealedBody() != nil {
		t.Fatalf("private repository sent %v and %v", reply, transcript)
	}
	if transcript.GetCanHoldReplies() {
		t.Fatal("a transcript without its held replies says there are none")
	}
}

func TestTranscriptWithoutAKeyClaimsNothingAboutHeldReplies_Chat_AC534616(t *testing.T) {
	c, _, keys := sealingClient()
	c.cloudControl = switchOnPolicy(targetPolicy{machine: config.CloudControlFull})
	c.contentKeys = commandKeys{userID: keys.userID, orgs: keys.orgs, keys: map[string][]byte{}, opens: keys.opens}
	redactor := c.newCloudRedactor()
	redactor.scope = []string{"a"}
	transcript := &pb.GetChatTranscriptResponse{HeldReplies: []*pb.HeldReply{heldReplyFixture()}, CanHoldReplies: true}
	redactor.redactForCloud(t.Context(), transcript)
	if len(transcript.GetHeldReplies()) != 0 || transcript.GetSealedBody() != nil {
		t.Fatalf("transcript = %v, want its body withheld", transcript)
	}
	if transcript.GetCanHoldReplies() {
		t.Fatal("a transcript without its held replies says there are none")
	}
}

// bossoCommandWait is how long bosso waits for a computer to answer.
const bossoCommandWait = 30 * time.Second

type stallingHandler struct{ *fakeCommandHandler }

func (stallingHandler) SendChatMessage(ctx context.Context, _, _ string, _, _ bool, _ ChatSendOptions) (*pb.SendChatMessageResponse, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestSendChatMessage_StopsBeforeTheRelayGivesUp_Chat_AC534614(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, handler, _ := sealingClient()
		c.commandHandler = stallingHandler{handler}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		answered := make(chan *pb.DaemonEvent, 1)
		c.dispatchCommand(ctx, &pb.OrchestratorCommand{CommandId: "s", Cmd: &pb.OrchestratorCommand_SendChatMessage{SendChatMessage: &pb.SendChatMessageCommand{AgentSessionId: "ca", Message: "carry on"}}}, answered)
		time.Sleep(bossoCommandWait - time.Second)
		select {
		case ev := <-answered:
			if ev.GetResult().GetOk() {
				t.Fatalf("answered %v, want a failure", ev)
			}
		default:
			t.Fatal("still sending when bosso is about to tell the sender that it failed")
		}
	})
}
