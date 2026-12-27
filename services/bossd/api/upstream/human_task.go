package upstream

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// HumanTaskCommands answers AnswerHumanTaskCommand, CancelHumanTaskCommand and
// AssignHumanTaskCommand.
// The daemon server implements it.
type HumanTaskCommands interface {
	AnswerHumanTask(ctx context.Context, req *connect.Request[pb.AnswerHumanTaskRequest]) (*connect.Response[pb.AnswerHumanTaskResponse], error)
	CancelHumanTask(ctx context.Context, req *connect.Request[pb.CancelHumanTaskRequest]) (*connect.Response[pb.CancelHumanTaskResponse], error)
	AssignHumanTask(ctx context.Context, req *connect.Request[pb.AssignHumanTaskRequest]) (*connect.Response[pb.AssignHumanTaskResponse], error)
}

// dispatchHumanTask runs asynchronously: it writes to the store and republishes
// the session, which must not hold up the command stream.
func (c *StreamClient) dispatchHumanTask(ctx context.Context, cmdID string, cmd *pb.OrchestratorCommand, outbound chan<- *pb.DaemonEvent) *pb.DaemonEvent {
	return c.runAsyncCommand(ctx, outbound, func() *pb.DaemonEvent {
		task, err := c.changeHumanTask(ctx, cmd)
		if err != nil {
			return commandErrCode(cmdID, err.Error(), classifyCommandError(err))
		}
		return &pb.DaemonEvent{Event: &pb.DaemonEvent_Result{Result: &pb.CommandResult{
			CommandId: cmdID,
			Ok:        true,
			Payload:   &pb.CommandResult_HumanTask{HumanTask: &pb.HumanTaskResult{State: task.GetState()}},
		}}}
	})
}

func (c *StreamClient) changeHumanTask(ctx context.Context, cmd *pb.OrchestratorCommand) (*pb.HumanTask, error) {
	handler, ok := c.commandHandler.(HumanTaskCommands)
	if !ok {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("human tasks are not wired"))
	}
	answer, cancel, assign := cmd.GetAnswerHumanTask(), cmd.GetCancelHumanTask(), cmd.GetAssignHumanTask()
	// Without the chat, the daemon would not check that the task is that chat's,
	// which is what bosso authorized.
	if answer.GetAgentSessionId() == "" && cancel.GetAgentSessionId() == "" && assign.GetAgentSessionId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("agent_session_id is required"))
	}
	if answer != nil {
		out, err := handler.AnswerHumanTask(ctx, connect.NewRequest(&pb.AnswerHumanTaskRequest{
			Id: answer.GetHumanTaskId(), AgentSessionId: answer.GetAgentSessionId(), Answer: answer.GetAnswer(), ConfidenceReason: answer.GetConfidenceReason(),
		}))
		if err != nil {
			return nil, err
		}
		return out.Msg.GetHumanTask(), nil
	}
	if assign != nil {
		out, err := handler.AssignHumanTask(ctx, connect.NewRequest(&pb.AssignHumanTaskRequest{
			Id: assign.GetHumanTaskId(), AgentSessionId: assign.GetAgentSessionId(), Assignee: assign.GetAssignee(),
		}))
		if err != nil {
			return nil, err
		}
		return out.Msg.GetHumanTask(), nil
	}
	out, err := handler.CancelHumanTask(ctx, connect.NewRequest(&pb.CancelHumanTaskRequest{
		Id: cancel.GetHumanTaskId(), AgentSessionId: cancel.GetAgentSessionId(),
	}))
	if err != nil {
		return nil, err
	}
	return out.Msg.GetHumanTask(), nil
}

// AnswerHumanTask implements HumanTaskCommands through the daemon server.
func (a *CommandHandlerAdapter) AnswerHumanTask(ctx context.Context, req *connect.Request[pb.AnswerHumanTaskRequest]) (*connect.Response[pb.AnswerHumanTaskResponse], error) {
	tasks, ok := a.Commands.(HumanTaskCommands)
	if !ok {
		return nil, errors.New("answer_human_task: human task commands not wired")
	}
	return tasks.AnswerHumanTask(ctx, req)
}

// CancelHumanTask implements HumanTaskCommands through the daemon server.
func (a *CommandHandlerAdapter) CancelHumanTask(ctx context.Context, req *connect.Request[pb.CancelHumanTaskRequest]) (*connect.Response[pb.CancelHumanTaskResponse], error) {
	tasks, ok := a.Commands.(HumanTaskCommands)
	if !ok {
		return nil, errors.New("cancel_human_task: human task commands not wired")
	}
	return tasks.CancelHumanTask(ctx, req)
}

// AssignHumanTask implements HumanTaskCommands through the daemon server.
func (a *CommandHandlerAdapter) AssignHumanTask(ctx context.Context, req *connect.Request[pb.AssignHumanTaskRequest]) (*connect.Response[pb.AssignHumanTaskResponse], error) {
	tasks, ok := a.Commands.(HumanTaskCommands)
	if !ok {
		return nil, errors.New("assign_human_task: human task commands not wired")
	}
	return tasks.AssignHumanTask(ctx, req)
}
