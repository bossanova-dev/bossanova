package upstream

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type humanTaskHandler struct {
	*fakeCommandHandler
	answered *pb.AnswerHumanTaskRequest
	canceled *pb.CancelHumanTaskRequest
	assigned *pb.AssignHumanTaskRequest
}

func (h *humanTaskHandler) AnswerHumanTask(_ context.Context, req *connect.Request[pb.AnswerHumanTaskRequest]) (*connect.Response[pb.AnswerHumanTaskResponse], error) {
	h.answered = req.Msg
	return connect.NewResponse(&pb.AnswerHumanTaskResponse{HumanTask: &pb.HumanTask{Id: "t-1", Title: "secret title", State: pb.HumanTaskState_HUMAN_TASK_STATE_ANSWERED}}), nil
}

func (h *humanTaskHandler) CancelHumanTask(_ context.Context, req *connect.Request[pb.CancelHumanTaskRequest]) (*connect.Response[pb.CancelHumanTaskResponse], error) {
	h.canceled = req.Msg
	return connect.NewResponse(&pb.CancelHumanTaskResponse{HumanTask: &pb.HumanTask{Id: "t-1", State: pb.HumanTaskState_HUMAN_TASK_STATE_CANCELED}}), nil
}

func (h *humanTaskHandler) AssignHumanTask(_ context.Context, req *connect.Request[pb.AssignHumanTaskRequest]) (*connect.Response[pb.AssignHumanTaskResponse], error) {
	h.assigned = req.Msg
	return connect.NewResponse(&pb.AssignHumanTaskResponse{HumanTask: &pb.HumanTask{Id: "t-1", State: pb.HumanTaskState_HUMAN_TASK_STATE_OPEN}}), nil
}

func TestHumanTaskCommands(t *testing.T) {
	c, handler, _ := sealingClient()
	tasks := &humanTaskHandler{fakeCommandHandler: handler}
	c.commandHandler = tasks
	body := sealRequest(t, &pb.ProxyAnswerHumanTaskRequest{AgentSessionId: "ca", HumanTaskId: "t-1", Answer: "Pro", ConfidenceReason: "They said so"}, "org-a", sealKeyA, []string{"agent_session_id", "human_task_id"})
	result := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "a", Cmd: &pb.OrchestratorCommand_AnswerHumanTask{AnswerHumanTask: &pb.AnswerHumanTaskCommand{AgentSessionId: "ca", HumanTaskId: "t-1", SealedBody: body}}})
	if result.GetHumanTask().GetState() != pb.HumanTaskState_HUMAN_TASK_STATE_ANSWERED {
		t.Fatalf("answer = %v", result)
	}
	if got := tasks.answered; got.GetAnswer() != "Pro" || got.GetConfidenceReason() != "They said so" || got.GetAgentSessionId() != "ca" || got.GetId() != "t-1" {
		t.Fatalf("daemon was asked %v, want the opened answer", got)
	}
	result = dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "c", Cmd: &pb.OrchestratorCommand_CancelHumanTask{CancelHumanTask: &pb.CancelHumanTaskCommand{AgentSessionId: "ca", HumanTaskId: "t-1"}}})
	if result.GetHumanTask().GetState() != pb.HumanTaskState_HUMAN_TASK_STATE_CANCELED || tasks.canceled.GetId() != "t-1" {
		t.Fatalf("cancel = %v, daemon was asked %v", result, tasks.canceled)
	}
	result = dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "h", Cmd: &pb.OrchestratorCommand_AssignHumanTask{AssignHumanTask: &pb.AssignHumanTaskCommand{AgentSessionId: "ca", HumanTaskId: "t-1", Assignee: "u-sam"}}})
	if result.GetHumanTask().GetState() != pb.HumanTaskState_HUMAN_TASK_STATE_OPEN || tasks.assigned.GetAssignee() != "u-sam" || tasks.assigned.GetAgentSessionId() != "ca" {
		t.Fatalf("assign = %v, daemon was asked %v", result, tasks.assigned)
	}
	// The chat is what bosso authorized, so a command without one is refused.
	tasks.canceled = nil
	result = dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "n", Cmd: &pb.OrchestratorCommand_CancelHumanTask{CancelHumanTask: &pb.CancelHumanTaskCommand{HumanTaskId: "t-1"}}})
	if result.GetOk() || tasks.canceled != nil {
		t.Fatalf("result = %v, daemon was asked %v; want a refusal", result, tasks.canceled)
	}
}
