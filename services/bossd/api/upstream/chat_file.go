package upstream

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// ChatFileCommands answers ReadChatFileCommand. Like ChatAgentCommands it is a
// separate capability, so handlers that predate it keep compiling.
type ChatFileCommands interface {
	ReadChatFile(ctx context.Context, req *connect.Request[pb.ReadChatFileRequest]) (*connect.Response[pb.ReadChatFileResponse], error)
}

// ReadChatFile implements ChatFileCommands through the daemon server.
func (a *CommandHandlerAdapter) ReadChatFile(ctx context.Context, req *connect.Request[pb.ReadChatFileRequest]) (*connect.Response[pb.ReadChatFileResponse], error) {
	files, ok := a.Commands.(ChatFileCommands)
	if !ok {
		return nil, errors.New("read_chat_file: chat file commands not wired")
	}
	return files.ReadChatFile(ctx, req)
}

// dispatchReadChatFile runs asynchronously because it may read the transcript.
func (c *StreamClient) dispatchReadChatFile(ctx context.Context, cmdID string, cmd *pb.ReadChatFileCommand, outbound chan<- *pb.DaemonEvent) *pb.DaemonEvent {
	handler, ok := c.commandHandler.(ChatFileCommands)
	if !ok {
		return commandErr(cmdID, "reading a chat's files is not wired")
	}
	return c.runAsyncCommand(ctx, outbound, func() *pb.DaemonEvent {
		// An empty session id would skip the daemon's ownership check.
		if cmd.GetSessionId() == "" {
			return commandErrCode(cmdID, "session_id is required", pb.CommandResult_ERROR_CODE_INVALID_ARGUMENT)
		}
		out, err := handler.ReadChatFile(ctx, connect.NewRequest(&pb.ReadChatFileRequest{
			SessionId: cmd.GetSessionId(), AgentSessionId: cmd.GetAgentSessionId(), FileName: cmd.GetFileName(), Offset: cmd.GetOffset(),
		}))
		if err != nil {
			return commandErrCode(cmdID, err.Error(), classifyCommandError(err))
		}
		return &pb.DaemonEvent{Event: &pb.DaemonEvent_Result{Result: &pb.CommandResult{
			CommandId: cmdID,
			Ok:        true,
			Payload:   &pb.CommandResult_ReadChatFile{ReadChatFile: out.Msg},
		}}}
	})
}
