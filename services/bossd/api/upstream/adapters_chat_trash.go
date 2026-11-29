package upstream

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// ListTrashedChats implements SessionCommandHandler.ListTrashedChats by
// delegating to the daemon's ListTrashedChats connect handler.
func (a *CommandHandlerAdapter) ListTrashedChats(ctx context.Context, sessionID string) (*pb.ListTrashedChatsResponse, error) {
	if a.Commands == nil {
		return nil, errors.New("list_trashed_chats: command server not wired")
	}
	resp, err := a.Commands.ListTrashedChats(ctx, connect.NewRequest(&pb.ListTrashedChatsRequest{SessionId: sessionID}))
	if err != nil {
		return nil, fmt.Errorf("list trashed chats: %w", err)
	}
	return resp.Msg, nil
}

// RestoreChat implements SessionCommandHandler.RestoreChat by delegating to the
// daemon's RestoreChat connect handler.
func (a *CommandHandlerAdapter) RestoreChat(ctx context.Context, sessionID, agentSessionID string) (*pb.RestoreChatResponse, error) {
	if a.Commands == nil {
		return nil, errors.New("restore_chat: command server not wired")
	}
	resp, err := a.Commands.RestoreChat(ctx, connect.NewRequest(&pb.RestoreChatRequest{SessionId: sessionID, AgentSessionId: agentSessionID}))
	if err != nil {
		return nil, fmt.Errorf("restore chat: %w", err)
	}
	return resp.Msg, nil
}
