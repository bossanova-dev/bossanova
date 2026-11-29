package upstream

import (
	"context"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// dispatchChatTrashCommand runs a chat-trash command asynchronously, like
// dispatchListChats. run sets the result's payload and returns the handler's
// error, which replaces the result with a classified command error.
func (c *StreamClient) dispatchChatTrashCommand(ctx context.Context, cmdID string, outbound chan<- *pb.DaemonEvent, run func(*pb.CommandResult) error) *pb.DaemonEvent {
	if c.commandHandler == nil {
		return commandErr(cmdID, "command handler not wired")
	}
	return c.runAsyncCommand(ctx, outbound, func() *pb.DaemonEvent {
		result := &pb.CommandResult{CommandId: cmdID, Ok: true}
		if err := run(result); err != nil {
			return commandErrCode(cmdID, err.Error(), classifyCommandError(err))
		}
		return &pb.DaemonEvent{Event: &pb.DaemonEvent_Result{Result: result}}
	})
}

// dispatchListTrashedChats wraps the session's trashed chats in a
// CommandResult{list_trashed_chats}.
func (c *StreamClient) dispatchListTrashedChats(ctx context.Context, cmdID string, req *pb.ListTrashedChatsCommand, outbound chan<- *pb.DaemonEvent) *pb.DaemonEvent {
	return c.dispatchChatTrashCommand(ctx, cmdID, outbound, func(result *pb.CommandResult) error {
		out, err := c.commandHandler.ListTrashedChats(ctx, req.GetSessionId())
		result.Payload = &pb.CommandResult_ListTrashedChats{ListTrashedChats: out}
		return err
	})
}

// dispatchRestoreChat wraps the restored chat in a CommandResult{restore_chat}.
// The command authorizes on its session alone: a trashed chat is invisible to
// the chat target lookup, and the restore matches only that session's trash.
func (c *StreamClient) dispatchRestoreChat(ctx context.Context, cmdID string, req *pb.RestoreChatCommand, outbound chan<- *pb.DaemonEvent) *pb.DaemonEvent {
	return c.dispatchChatTrashCommand(ctx, cmdID, outbound, func(result *pb.CommandResult) error {
		out, err := c.commandHandler.RestoreChat(ctx, req.GetSessionId(), req.GetAgentSessionId())
		result.Payload = &pb.CommandResult_RestoreChat{RestoreChat: out}
		return err
	})
}
