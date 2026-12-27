package cloudrpc

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func (f *fakeChatOrchestrator) ProxyAnswerHumanTask(_ context.Context, req *connect.Request[pb.ProxyAnswerHumanTaskRequest]) (*connect.Response[pb.ProxyAnswerHumanTaskResponse], error) {
	f.answerTaskReq = openedSealed(req.Msg)
	return connect.NewResponse(&pb.ProxyAnswerHumanTaskResponse{State: pb.HumanTaskState_HUMAN_TASK_STATE_ANSWERED}), nil
}

func TestRemoteClientHumanTasks(t *testing.T) {
	t.Parallel()
	c, fake := newTestRemote(t)
	fake.listSessResp = &pb.ProxyListSessionsResponse{Sessions: []*pb.Session{
		{Id: "sess-1", HumanTasks: []*pb.HumanTask{{Id: "late", SessionId: "sess-1", AgentSessionId: "agent-9", CreatedAt: &timestamppb.Timestamp{Seconds: 2}}}},
		{Id: "sess-2", HumanTasks: []*pb.HumanTask{{Id: "early", SessionId: "sess-2", AgentSessionId: "agent-8", CreatedAt: &timestamppb.Timestamp{Seconds: 1}}}},
	}}
	tasks, err := c.ListHumanTasks(t.Context(), &pb.ListHumanTasksRequest{})
	if err != nil || len(tasks) != 2 || tasks[0].GetId() != "early" {
		t.Fatalf("list = %v, %v; want both, oldest first", tasks, err)
	}
	if one, err := c.ListHumanTasks(t.Context(), &pb.ListHumanTasksRequest{SessionId: "sess-1"}); err != nil || len(one) != 1 || one[0].GetId() != "late" {
		t.Fatalf("one session = %v, %v", one, err)
	}
	answered, err := c.AnswerHumanTask(t.Context(), &pb.AnswerHumanTaskRequest{Id: "late", Answer: "Pro"})
	if err != nil || answered.GetState() != pb.HumanTaskState_HUMAN_TASK_STATE_ANSWERED {
		t.Fatalf("answer = %v, %v", answered, err)
	}
	if req := fake.answerTaskReq; req.GetSessionId() != "sess-1" || req.GetAgentSessionId() != "agent-9" || req.GetHumanTaskId() != "late" || req.GetAnswer() != "Pro" {
		t.Fatalf("request = %v", req)
	}
	if _, err := c.AnswerHumanTask(t.Context(), &pb.AnswerHumanTaskRequest{Id: "gone", Answer: "Pro"}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("unknown task: err = %v, want NotFound", err)
	}
}
