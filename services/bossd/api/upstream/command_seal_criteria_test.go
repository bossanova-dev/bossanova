package upstream

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"google.golang.org/protobuf/proto"
)

type answeringHandler struct {
	*fakeCommandHandler
	answered chan *pb.AnswerChatQuestionCommand
}

func (h answeringHandler) AnswerChatQuestion(_ context.Context, cmd *pb.AnswerChatQuestionCommand) (*pb.AnswerChatQuestionResult, error) {
	h.answered <- cmd
	return &pb.AnswerChatQuestionResult{IsAnswered: true}, nil
}

func (h answeringHandler) StopChat(context.Context, *pb.StopChatCommand) error { return nil }

func (h answeringHandler) WithdrawHeldReply(context.Context, *connect.Request[pb.WithdrawHeldReplyRequest]) (*connect.Response[pb.WithdrawHeldReplyResponse], error) {
	return connect.NewResponse(&pb.WithdrawHeldReplyResponse{}), nil
}

func TestOpensSealedSessionCreate_Sessions_AC287501(t *testing.T) {
	c, _, _ := sealingClient()
	creator := &fakeCreator{chunks: []*pb.SessionCreateChunk{{CommandId: "create", Body: &pb.SessionCreateChunk_Created{Created: &pb.Session{Id: "new"}}}}}
	c.creator = creator
	req := &pb.ProxyCreateSessionRequest{RepoId: "a", Title: "secret title", Plan: "secret plan", TrackerIssue: &pb.TrackerIssue{ExternalId: "ENG-1", Description: "secret issue"}}
	sealed, err := envelope.Seal(req, &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: "org-a", KeyVersion: 1}, []string{"repo_id"}, cloudBodySealer{key: sealKeyA})
	if err != nil {
		t.Fatal(err)
	}
	ev := c.dispatchCommand(t.Context(), &pb.OrchestratorCommand{CommandId: "create", Cmd: &pb.OrchestratorCommand_CreateSession{CreateSession: &pb.CreateSessionCommand{
		RepoId: "a", BaseBranch: "main", TrackerIssue: sealed.GetTrackerIssue(), SealedBody: sealed.GetSealedBody(),
	}}}, make(chan *pb.DaemonEvent, 4))
	got := creator.lastCmd
	if !ev.GetResult().GetOk() || got.GetTitle() != "secret title" || got.GetPlan() != "secret plan" || got.GetTrackerIssue().GetDescription() != "secret issue" {
		t.Fatalf("result %v, creator got %v", ev.GetResult(), got)
	}
	if got.GetBaseBranch() != "main" || got.GetTrackerIssue().GetExternalId() != "ENG-1" || got.GetSealedBody() != nil {
		t.Fatalf("opened create arm lost its header or kept its sealed body: %v", got)
	}
}

func TestOpensSealedAnswer_Chat_AC287501(t *testing.T) {
	c, handler, _ := sealingClient()
	answers := answeringHandler{fakeCommandHandler: handler, answered: make(chan *pb.AnswerChatQuestionCommand, 1)}
	c.commandHandler = answers
	body := sealRequest(t, &pb.ProxyAnswerChatQuestionRequest{AgentSessionId: "ca", QuestionId: "q-1", Answer: &pb.ProxyAnswerChatQuestionRequest_Text{Text: "Mango"}}, "org-a", sealKeyA, []string{"agent_session_id", "question_id"})
	result := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "answer", Cmd: &pb.OrchestratorCommand_AnswerChatQuestion{AnswerChatQuestion: &pb.AnswerChatQuestionCommand{
		AgentSessionId: "ca", QuestionId: "q-1", SealedBody: body,
	}}})
	if !result.GetOk() {
		t.Fatalf("answer result = %v", result)
	}
	if got := <-answers.answered; got.GetText() != "Mango" || got.GetQuestionId() != "q-1" || got.GetSealedBody() != nil {
		t.Fatalf("handler got %v, want the opened answer", got)
	}
}

func TestOpensSealedCronUpdate_ScheduledJobs_AC287501(t *testing.T) {
	c, handler, _ := sealingClient()
	handler.updateCronResult = &pb.UpdateCronJobResponse{CronJob: &pb.CronJob{Id: "ja", RepoId: "a"}}
	body := sealRequest(t, &pb.ProxyUpdateCronJobRequest{Id: "ja", Prompt: proto.String("secret prompt"), GateCommand: proto.String("secret gate")}, "org-a", sealKeyA, []string{"id"})
	result := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "update", Cmd: &pb.OrchestratorCommand_UpdateCronJob{UpdateCronJob: &pb.UpdateCronJobCommand{Id: "ja", SealedBody: body}}})
	got := handler.updateCronCmd
	if !result.GetOk() || got.GetPrompt() != "secret prompt" || got.GetGateCommand() != "secret gate" || got.GetSealedBody() != nil {
		t.Fatalf("result %v, handler got %v", result, got)
	}
	if result.GetUpdateCronJob().GetCronJob().GetId() != "ja" {
		t.Fatalf("update result lost its job: %v", result)
	}
}

func TestUnboundCommandErrorKeepsItsText_MultiSurfaceJourneys_AC287501(t *testing.T) {
	c, _, _ := sealingClient()
	refused := dispatchResult(t, c, sendCommand("cb", nil))
	if refused.GetOk() || refused.GetError() == "" || refused.GetSealedError() != nil {
		t.Fatalf("unbound refusal = %v, want plaintext daemon text", refused)
	}
}
