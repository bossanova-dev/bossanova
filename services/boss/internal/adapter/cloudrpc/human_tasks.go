package cloudrpc

import (
	"context"
	"errors"
	"slices"

	"connectrpc.com/connect"

	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// --- Human tasks: what agent chats need a person for ---
//
// The cloud holds a session's open tasks with the session, sealed, and nothing
// else of them. So reading is reading sessions, and a closed task is known only
// to the machine it ran on.

var errClosedHumanTasksLocal = connect.NewError(connect.CodeUnimplemented,
	errors.New("closed tasks stay on the machine they were asked on; run this there without --remote"))

func (c *RemoteClient) CreateHumanTask(context.Context, *pb.CreateHumanTaskRequest) (*pb.HumanTask, error) {
	return nil, rpcerror.WrapError(errLocalOnly("asking a person"))
}

func (c *RemoteClient) ListHumanTasks(ctx context.Context, req *pb.ListHumanTasksRequest) ([]*pb.HumanTask, error) {
	if req.GetShouldIncludeClosed() {
		return nil, rpcerror.WrapError(errClosedHumanTasksLocal)
	}
	resp, err := c.rpc.ProxyListSessions(ctx, connect.NewRequest(&pb.ProxyListSessionsRequest{}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	var tasks []*pb.HumanTask
	for _, sess := range resp.Msg.GetSessions() {
		if id := req.GetSessionId(); id == "" || id == sess.GetId() {
			tasks = append(tasks, sess.GetHumanTasks()...)
		}
	}
	slices.SortStableFunc(tasks, func(a, b *pb.HumanTask) int { return a.GetCreatedAt().AsTime().Compare(b.GetCreatedAt().AsTime()) })
	return tasks, nil
}

func (c *RemoteClient) GetHumanTask(ctx context.Context, id string) (*pb.HumanTask, error) {
	tasks, err := c.ListHumanTasks(ctx, &pb.ListHumanTasksRequest{})
	if err != nil {
		return nil, err
	}
	for _, task := range tasks {
		if task.GetId() == id {
			return task, nil
		}
	}
	return nil, rpcerror.WrapError(connect.NewError(connect.CodeNotFound, errors.New("no such open task")))
}

func (c *RemoteClient) AnswerHumanTask(ctx context.Context, req *pb.AnswerHumanTaskRequest) (*pb.HumanTask, error) {
	task, err := c.GetHumanTask(ctx, req.GetId())
	if err != nil {
		return nil, err
	}
	resp, err := c.rpc.ProxyAnswerHumanTask(ctx, connect.NewRequest(&pb.ProxyAnswerHumanTaskRequest{
		SessionId: task.GetSessionId(), AgentSessionId: task.GetAgentSessionId(), HumanTaskId: task.GetId(),
		Answer: req.GetAnswer(), ConfidenceReason: req.GetConfidenceReason(),
	}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	task.State, task.Answer, task.ConfidenceReason = resp.Msg.GetState(), req.GetAnswer(), req.GetConfidenceReason()
	task.DeliveryState = pb.HumanTaskDeliveryState_HUMAN_TASK_DELIVERY_STATE_WAITING
	return task, nil
}

func (c *RemoteClient) CancelHumanTask(ctx context.Context, id string) (*pb.HumanTask, error) {
	task, err := c.GetHumanTask(ctx, id)
	if err != nil {
		return nil, err
	}
	resp, err := c.rpc.ProxyCancelHumanTask(ctx, connect.NewRequest(&pb.ProxyCancelHumanTaskRequest{
		SessionId: task.GetSessionId(), AgentSessionId: task.GetAgentSessionId(), HumanTaskId: task.GetId(),
	}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	task.State = resp.Msg.GetState()
	return task, nil
}

// AssignHumanTask gives back the name it was asked for: the cloud does not say
// which member the machine found.
func (c *RemoteClient) AssignHumanTask(ctx context.Context, id, assignee string) (*pb.HumanTask, error) {
	task, err := c.GetHumanTask(ctx, id)
	if err != nil {
		return nil, err
	}
	resp, err := c.rpc.ProxyAssignHumanTask(ctx, connect.NewRequest(&pb.ProxyAssignHumanTaskRequest{
		SessionId: task.GetSessionId(), AgentSessionId: task.GetAgentSessionId(), HumanTaskId: task.GetId(), Assignee: assignee,
	}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	task.State, task.AssigneeUserId, task.AssigneeName = resp.Msg.GetState(), "", assignee
	return task, nil
}
