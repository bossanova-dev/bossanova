package upstream

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// AgentSignInServer is the part of the daemon's server that signs in to agents.
type AgentSignInServer interface {
	StartAgentSignIn(ctx context.Context, req *connect.Request[pb.StartAgentSignInRequest]) (*connect.Response[pb.StartAgentSignInResponse], error)
	GetAgentSignIn(ctx context.Context, req *connect.Request[pb.GetAgentSignInRequest]) (*connect.Response[pb.GetAgentSignInResponse], error)
	SubmitAgentSignInCode(ctx context.Context, req *connect.Request[pb.SubmitAgentSignInCodeRequest]) (*connect.Response[pb.SubmitAgentSignInCodeResponse], error)
	CancelAgentSignIn(ctx context.Context, req *connect.Request[pb.CancelAgentSignInRequest]) (*connect.Response[pb.CancelAgentSignInResponse], error)
}

var errAgentSignInNotWired = errors.New("agent sign-in handler not wired")

func (c *StreamClient) dispatchAgentSignIn(ctx context.Context, cmdID string, cmd *pb.OrchestratorCommand, outbound chan<- *pb.DaemonEvent) *pb.DaemonEvent {
	var server AgentSignInServer
	if c.agentSignIn != nil {
		server = c.agentSignIn()
	}
	if server == nil {
		return commandErr(cmdID, errAgentSignInNotWired.Error())
	}
	ctx = c.withOwnerErrorScope(ctx)
	return c.runAsyncCommand(ctx, outbound, func() *pb.DaemonEvent {
		var signIn *pb.AgentSignIn
		var err error
		switch cmd.GetCmd().(type) {
		case *pb.OrchestratorCommand_StartAgentSignIn:
			start := cmd.GetStartAgentSignIn()
			var resp *connect.Response[pb.StartAgentSignInResponse]
			if resp, err = server.StartAgentSignIn(ctx, connect.NewRequest(&pb.StartAgentSignInRequest{Provider: start.GetProvider(), AccountId: start.GetAccountId()})); err == nil {
				signIn = resp.Msg.GetSignIn()
			}
		case *pb.OrchestratorCommand_GetAgentSignIn:
			var resp *connect.Response[pb.GetAgentSignInResponse]
			if resp, err = server.GetAgentSignIn(ctx, connect.NewRequest(&pb.GetAgentSignInRequest{Id: cmd.GetGetAgentSignIn().GetId()})); err == nil {
				signIn = resp.Msg.GetSignIn()
			}
		case *pb.OrchestratorCommand_SubmitAgentSignInCode:
			submit := cmd.GetSubmitAgentSignInCode()
			var resp *connect.Response[pb.SubmitAgentSignInCodeResponse]
			if resp, err = server.SubmitAgentSignInCode(ctx, connect.NewRequest(&pb.SubmitAgentSignInCodeRequest{Id: submit.GetId(), Code: submit.GetCode()})); err == nil {
				signIn = resp.Msg.GetSignIn()
			}
		default:
			_, err = server.CancelAgentSignIn(ctx, connect.NewRequest(&pb.CancelAgentSignInRequest{Id: cmd.GetCancelAgentSignIn().GetId()}))
		}
		if err != nil {
			return commandErrCode(cmdID, errorWords(err), classifyCommandError(err))
		}
		result := &pb.CommandResult{CommandId: cmdID, Ok: true}
		if signIn != nil {
			result.Payload = &pb.CommandResult_AgentSignIn{AgentSignIn: signIn}
		}
		return &pb.DaemonEvent{Event: &pb.DaemonEvent_Result{Result: result}}
	})
}
