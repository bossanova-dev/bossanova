package cloudrpc

import (
	"context"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// ListTrashedChats proxies a session's trash read through the orchestrator,
// which routes it by session_id to the owning daemon.
func (c *RemoteClient) ListTrashedChats(ctx context.Context, sessionID string) ([]*pb.AgentChat, error) {
	resp, err := c.rpc.ProxyListTrashedChats(ctx, connect.NewRequest(&pb.ProxyListTrashedChatsRequest{SessionId: sessionID}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetChats(), nil
}

// RestoreChat proxies a restore through the orchestrator, routed by session_id.
func (c *RemoteClient) RestoreChat(ctx context.Context, sessionID, agentSessionID string) (*pb.AgentChat, error) {
	resp, err := c.rpc.ProxyRestoreChat(ctx, connect.NewRequest(&pb.ProxyRestoreChatRequest{SessionId: sessionID, AgentSessionId: agentSessionID}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetChat(), nil
}
