package upstream

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/daemoncaps"
	"github.com/recurser/bossd/internal/contentkeys"
)

// AddedAgentServer is the part of the daemon's server that adds agents.
type AddedAgentServer interface {
	ListAddableAgents(context.Context, *connect.Request[pb.ListAddableAgentsRequest]) (*connect.Response[pb.ListAddableAgentsResponse], error)
	SaveAgent(context.Context, *connect.Request[pb.SaveAgentRequest]) (*connect.Response[pb.SaveAgentResponse], error)
	RemoveAgent(context.Context, *connect.Request[pb.RemoveAgentRequest]) (*connect.Response[pb.RemoveAgentResponse], error)
}

var errAddedAgentsNotWired = errors.New("added agents handler not wired")

func (c *StreamClient) dispatchAddedAgents(ctx context.Context, cmdID string, cmd *pb.OrchestratorCommand, outbound chan<- *pb.DaemonEvent) *pb.DaemonEvent {
	var server AddedAgentServer
	if c.addedAgents != nil {
		server = c.addedAgents()
	}
	if server == nil {
		return commandErr(cmdID, errAddedAgentsNotWired.Error())
	}
	// A relay that could read the agent's key has already exposed it, so
	// keeping it would only hide that.
	if sealed, _ := ctx.Value(sealedCommandKey{}).(bool); !sealed && cmd.GetSaveAgent().GetVariableValue() != "" {
		return commandErrCode(cmdID, daemoncaps.AgentVariableUnsealedText, pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION)
	}
	ctx = c.withOwnerErrorScope(ctx)
	return c.runAsyncCommand(ctx, outbound, func() *pb.DaemonEvent {
		result := &pb.CommandResult{CommandId: cmdID, Ok: true}
		var err error
		switch cmd.GetCmd().(type) {
		case *pb.OrchestratorCommand_ListAddableAgents:
			var resp *connect.Response[pb.ListAddableAgentsResponse]
			if resp, err = server.ListAddableAgents(ctx, connect.NewRequest(&pb.ListAddableAgentsRequest{})); err == nil {
				result.Payload = &pb.CommandResult_ListAddableAgents{ListAddableAgents: resp.Msg}
			}
		case *pb.OrchestratorCommand_SaveAgent:
			save := cmd.GetSaveAgent()
			var resp *connect.Response[pb.SaveAgentResponse]
			if resp, err = server.SaveAgent(ctx, connect.NewRequest(&pb.SaveAgentRequest{
				Name: save.GetName(), IsFromRegistry: save.GetIsFromRegistry(), Command: save.GetCommand(),
				VariableName: save.GetVariableName(), VariableValue: save.GetVariableValue(),
			})); err == nil {
				result.Payload = &pb.CommandResult_SaveAgent{SaveAgent: resp.Msg}
			}
		default:
			_, err = server.RemoveAgent(ctx, connect.NewRequest(&pb.RemoveAgentRequest{Name: cmd.GetRemoveAgent().GetName()}))
		}
		if err != nil {
			return commandErrCode(cmdID, errorWords(err), classifyCommandError(err))
		}
		return &pb.DaemonEvent{Event: &pb.DaemonEvent_Result{Result: result}}
	})
}

// withOwnerErrorScope seals the errors of a command that came unsealed, so
// nothing says whose key they take, for the machine's owner.
func (c *StreamClient) withOwnerErrorScope(ctx context.Context) context.Context {
	if _, ok := ctx.Value(sealedCommandScopeKey{}).(contentkeys.Scope); !ok && c.contentKeys != nil {
		if scope, known := c.contentKeys.UserScope(); known {
			return context.WithValue(ctx, sealedCommandScopeKey{}, scope)
		}
	}
	return ctx
}

// errorWords is an error without the code connect writes in front of it, because
// people read these.
func errorWords(err error) string {
	var coded *connect.Error
	if errors.As(err, &coded) {
		return coded.Message()
	}
	return err.Error()
}
