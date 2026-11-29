package daemonrpc

import (
	"context"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// unaryMsg unwraps a unary daemon response, wrapping its error the way every
// LocalClient call does. A failed call returns a nil message, whose generated
// getters are nil-safe.
func unaryMsg[T any](resp *connect.Response[T], err error) (*T, error) {
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}

// ListTrashedChats returns a session's trashed chats, most recently trashed
// first.
func (c *LocalClient) ListTrashedChats(ctx context.Context, sessionID string) ([]*pb.AgentChat, error) {
	out, err := unaryMsg(c.rpc.ListTrashedChats(ctx, connect.NewRequest(&pb.ListTrashedChatsRequest{SessionId: sessionID})))
	return out.GetChats(), err
}

// RestoreChat takes a chat out of sessionID's trash and returns it.
func (c *LocalClient) RestoreChat(ctx context.Context, sessionID, agentSessionID string) (*pb.AgentChat, error) {
	out, err := unaryMsg(c.rpc.RestoreChat(ctx, connect.NewRequest(&pb.RestoreChatRequest{SessionId: sessionID, AgentSessionId: agentSessionID})))
	return out.GetChat(), err
}
