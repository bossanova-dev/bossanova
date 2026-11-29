package ui

import (
	"context"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// ChatTrashClient reads and restores a session's deleted chats. The chat list
// counts them for [u]ndelete and the chat trash screen restores them, so both
// screens embed this one contract.
type ChatTrashClient interface {
	ListTrashedChats(ctx context.Context, sessionID string) ([]*pb.AgentChat, error)
	RestoreChat(ctx context.Context, sessionID, agentSessionID string) (*pb.AgentChat, error)
}
