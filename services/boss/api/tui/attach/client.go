package attach

import (
	"context"

	"github.com/recurser/boss/internal/domain/rpc"

	"github.com/recurser/boss/internal/attachprocess"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// Client is the chat/session service consumed by the attach screen.
type Client interface {
	GetSession(context.Context, string, rpc.SessionReadOptions) (*pb.Session, error)
	ListRepos(context.Context) ([]*pb.Repo, error)
	ListChats(context.Context, string) ([]*pb.AgentChat, error)
	RecordChat(context.Context, *pb.RecordChatRequest) (*pb.AgentChat, error)
	UpdateChatTitle(context.Context, string, string) error
	DeleteChat(context.Context, string, pb.DeleteChatRequest_DeletionReason) error
	ReportChatStatus(context.Context, []*pb.ChatStatusReport) error
	DescribeChatLaunch(context.Context, string) (*pb.DescribeChatLaunchResponse, error)
}

// Executor constructs the interactive process handed to Bubble Tea.
type Executor interface {
	Command(string, ...string) *attachprocess.Command
}

// chatPools is a new chat's pool choice: the pool of its main agent and the pool
// of its subagents that name no model. Unset fields stay off the request so the
// chat follows its session's binding. A subagentPool that points at "" is sent
// as the explicit empty value, which keeps the subagents on the chat's own main
// pool even when the session sets one.
type chatPools struct {
	pool         string
	subagentPool *string
}

// operatorChatRequest is the RecordChat request for a chat this screen opens.
// An empty agentName stays unset so the daemon keeps the session's agent. The
// pools apply only to a new chat: a resumed chat keeps the binding it had.
func operatorChatRequest(sessionID, agentSessionID, agentName string, resume bool, pools chatPools) *pb.RecordChatRequest {
	req := &pb.RecordChatRequest{SessionId: sessionID, AgentSessionId: agentSessionID, Title: "New chat", Role: pb.ChatRole_CHAT_ROLE_OPERATOR, Resume: resume}
	if agentName != "" {
		req.AgentName = &agentName
	}
	if resume {
		return req
	}
	if pools.pool != "" {
		req.Pool = &pools.pool
	}
	if pools.subagentPool != nil {
		subagentPool := *pools.subagentPool
		req.SubagentPool = &subagentPool
	}
	return req
}
