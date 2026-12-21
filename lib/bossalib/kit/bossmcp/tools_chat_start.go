package bossmcp

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// registerChatStartTools registers start_chat and record_chat, the two tools
// that create or resume an agent chat through RecordChat.
func registerChatStartTools(server *mcp.Server, backend Backend, opts Options) {
	addTool(server, opts, &mcp.Tool{
		Name:        "start_chat",
		Description: "Start a new live agent chat inside an EXISTING session (create_session makes a new session). Spawns a sibling agent in the session's worktree and returns the chat with its agent_session_id, the handle for send_chat_message, get_chat_transcript and delete_chat. To resume a chat whose agent_session_id you hold, use record_chat.",
		// Not read-only, not idempotent: each call creates a distinct new chat.
		Annotations: &mcp.ToolAnnotations{},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args StartChatArgs) (*mcp.CallToolResult, any, error) {
		// Mint the agent_session_id here (matching daemon + web) and reuse the
		// existing RecordChat(resume=false) primitive, which spawns a fresh live
		// tmux agent in the session's worktree.
		id := uuid.NewString()
		out, err := backend.RecordChat(ctx, &pb.RecordChatRequest{
			SessionId:      args.SessionID,
			AgentSessionId: id,
			Title:          args.Title,
			AgentName:      optionalString(args.AgentName),
			Model:          optionalString(args.Model),
			Effort:         optionalString(args.Effort),
			Pool:           args.Pool,
			SubagentPool:   args.SubagentPool,
		})
		if err != nil {
			return errorResult(err), nil, nil
		}
		// RecordChat still succeeds when the daemon host has no tmux available:
		// its spawn step no-ops, persisting a chat row but never starting a live
		// agent, and the resulting tmux_session_name comes back empty. start_chat
		// promises a live chat the caller can immediately send_chat_message to, so
		// a missing pane is a failure — reject rather than hand back an
		// agent_session_id with nothing listening behind it.
		if out.GetTmuxSessionName() == "" {
			return errorResult(fmt.Errorf("start_chat could not spawn a live agent: no tmux session was created for chat %s (is tmux available on the daemon host?)", id)), nil, nil
		}
		r, err := jsonResult(out)
		return r, nil, err
	})

	addTool(server, opts, &mcp.Tool{
		Name:        "record_chat",
		Description: "Register or resume an agent chat whose agent_session_id you hold, e.g. one an agent plugin made. To start a new chat, use start_chat.",
		Annotations: &mcp.ToolAnnotations{},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args RecordChatArgs) (*mcp.CallToolResult, any, error) {
		out, err := backend.RecordChat(ctx, &pb.RecordChatRequest{
			SessionId:      args.SessionID,
			AgentSessionId: args.AgentSessionID,
			Title:          args.Title,
			AgentName:      optionalString(args.AgentName),
			Resume:         args.Resume,
		})
		if err != nil {
			return errorResult(err), nil, nil
		}
		r, err := jsonResult(out)
		return r, nil, err
	})
}
