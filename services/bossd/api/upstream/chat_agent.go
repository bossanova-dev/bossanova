package upstream

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// ChatAgentCommands answers AnswerChatQuestionCommand, StopChatCommand and
// WithdrawHeldReplyCommand. It is a separate capability of the command
// handler, not a SessionCommandHandler method, so handlers that predate it
// keep compiling and answer that the command is not wired.
type ChatAgentCommands interface {
	AnswerChatQuestion(ctx context.Context, cmd *pb.AnswerChatQuestionCommand) (*pb.AnswerChatQuestionResult, error)
	StopChat(ctx context.Context, cmd *pb.StopChatCommand) error
	WithdrawHeldReply(ctx context.Context, req *connect.Request[pb.WithdrawHeldReplyRequest]) (*connect.Response[pb.WithdrawHeldReplyResponse], error)
}

// AnswerChatQuestion implements ChatAgentCommands through the daemon server,
// which is the adapter's Commands.
func (a *CommandHandlerAdapter) AnswerChatQuestion(ctx context.Context, cmd *pb.AnswerChatQuestionCommand) (*pb.AnswerChatQuestionResult, error) {
	agents, ok := a.Commands.(ChatAgentCommands)
	if !ok {
		return nil, errors.New("answer_chat_question: chat agent commands not wired")
	}
	return agents.AnswerChatQuestion(ctx, cmd)
}

// StopChat implements ChatAgentCommands through the daemon server.
func (a *CommandHandlerAdapter) StopChat(ctx context.Context, cmd *pb.StopChatCommand) error {
	agents, ok := a.Commands.(ChatAgentCommands)
	if !ok {
		return errors.New("stop_chat: chat agent commands not wired")
	}
	return agents.StopChat(ctx, cmd)
}

// WithdrawHeldReply implements ChatAgentCommands through the daemon server.
func (a *CommandHandlerAdapter) WithdrawHeldReply(ctx context.Context, req *connect.Request[pb.WithdrawHeldReplyRequest]) (*connect.Response[pb.WithdrawHeldReplyResponse], error) {
	agents, ok := a.Commands.(ChatAgentCommands)
	if !ok {
		return nil, errors.New("withdraw_held_reply: chat agent commands not wired")
	}
	return agents.WithdrawHeldReply(ctx, req)
}

// dispatchChatAgent routes the commands that act on one chat's agent.
func (c *StreamClient) dispatchChatAgent(ctx context.Context, cmdID string, cmd *pb.OrchestratorCommand, outbound chan<- *pb.DaemonEvent) *pb.DaemonEvent {
	if stop := cmd.GetStopChat(); stop != nil {
		return c.dispatchStopChat(ctx, cmdID, stop, outbound)
	}
	if withdraw := cmd.GetWithdrawHeldReply(); withdraw != nil {
		return c.dispatchWithdrawHeldReply(ctx, cmdID, withdraw, outbound)
	}
	return c.dispatchAnswerChatQuestion(ctx, cmdID, cmd.GetAnswerChatQuestion(), outbound)
}

// dispatchAnswerChatQuestion runs asynchronously: the daemon watches the pane
// for a few seconds to confirm the agent took the answer.
func (c *StreamClient) dispatchAnswerChatQuestion(ctx context.Context, cmdID string, req *pb.AnswerChatQuestionCommand, outbound chan<- *pb.DaemonEvent) *pb.DaemonEvent {
	handler, ok := c.commandHandler.(ChatAgentCommands)
	if !ok {
		return commandErr(cmdID, "answering a chat question is not wired")
	}
	return c.runAsyncCommand(ctx, outbound, func() *pb.DaemonEvent {
		out, err := handler.AnswerChatQuestion(ctx, req)
		if err != nil {
			return commandFailure(cmdID, err)
		}
		return &pb.DaemonEvent{Event: &pb.DaemonEvent_Result{Result: &pb.CommandResult{
			CommandId: cmdID,
			Ok:        true,
			Payload:   &pb.CommandResult_AnswerChatQuestion{AnswerChatQuestion: out},
		}}}
	})
}

// dispatchStopChat runs asynchronously because ending a pane waits on tmux.
func (c *StreamClient) dispatchStopChat(ctx context.Context, cmdID string, req *pb.StopChatCommand, outbound chan<- *pb.DaemonEvent) *pb.DaemonEvent {
	handler, ok := c.commandHandler.(ChatAgentCommands)
	if !ok {
		return commandErr(cmdID, "stopping a chat is not wired")
	}
	return c.runAsyncCommand(ctx, outbound, func() *pb.DaemonEvent {
		if err := handler.StopChat(ctx, req); err != nil {
			return commandFailure(cmdID, err)
		}
		return &pb.DaemonEvent{Event: &pb.DaemonEvent_Result{Result: &pb.CommandResult{CommandId: cmdID, Ok: true}}}
	})
}

func (c *StreamClient) dispatchWithdrawHeldReply(ctx context.Context, cmdID string, cmd *pb.WithdrawHeldReplyCommand, outbound chan<- *pb.DaemonEvent) *pb.DaemonEvent {
	handler, ok := c.commandHandler.(ChatAgentCommands)
	if !ok {
		return commandErr(cmdID, "withdrawing a held reply is not wired")
	}
	return c.runAsyncCommand(ctx, outbound, func() *pb.DaemonEvent {
		// An empty session id would skip the daemon's ownership check.
		if cmd.GetSessionId() == "" {
			return commandErrCode(cmdID, "session_id is required", pb.CommandResult_ERROR_CODE_INVALID_ARGUMENT)
		}
		out, err := handler.WithdrawHeldReply(ctx, connect.NewRequest(&pb.WithdrawHeldReplyRequest{
			SessionId: cmd.GetSessionId(), AgentSessionId: cmd.GetAgentSessionId(), HeldReplyId: cmd.GetHeldReplyId(),
		}))
		if err != nil {
			return commandFailure(cmdID, err)
		}
		return &pb.DaemonEvent{Event: &pb.DaemonEvent_Result{Result: &pb.CommandResult{
			CommandId: cmdID,
			Ok:        true,
			Payload:   &pb.CommandResult_WithdrawHeldReply{WithdrawHeldReply: out.Msg},
		}}}
	})
}

// setOrNil is value for an optional field, unset when value is empty.
func setOrNil(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// ChatSendOptions names the files a send attaches, the upload ids and the user
// who must have uploaded them, whether the daemon may keep the message while
// the terminal cannot take it, and the chat or script that sends it when no
// person does.
type ChatSendOptions struct {
	UploadIDs           []string
	ActingUserID        string
	ShouldHoldIfBlocked bool
	RequesterChatID     string
	IsScript            bool
}
