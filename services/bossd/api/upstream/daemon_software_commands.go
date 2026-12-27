package upstream

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/contentkeys"
)

// SoftwareServer is the part of the daemon's server that updates and restarts it.
type SoftwareServer interface {
	GetDaemonSoftware(context.Context, *connect.Request[pb.GetDaemonSoftwareRequest]) (*connect.Response[pb.GetDaemonSoftwareResponse], error)
	UpdateDaemonSoftware(context.Context, *connect.Request[pb.UpdateDaemonSoftwareRequest]) (*connect.Response[pb.UpdateDaemonSoftwareResponse], error)
	RestartDaemon(context.Context, *connect.Request[pb.RestartDaemonRequest]) (*connect.Response[pb.RestartDaemonResponse], error)
}

var errSoftwareNotWired = errors.New("software handler not wired")

func (c *StreamClient) dispatchDaemonSoftware(ctx context.Context, cmdID string, cmd *pb.OrchestratorCommand, outbound chan<- *pb.DaemonEvent) *pb.DaemonEvent {
	var server SoftwareServer
	if c.software != nil {
		server = c.software()
	}
	if server == nil {
		return commandErr(cmdID, errSoftwareNotWired.Error())
	}
	// None of these is sealed, so nothing else says whose key their errors take.
	if _, ok := ctx.Value(sealedCommandScopeKey{}).(contentkeys.Scope); !ok && c.contentKeys != nil {
		if scope, known := c.contentKeys.UserScope(); known {
			ctx = context.WithValue(ctx, sealedCommandScopeKey{}, scope)
		}
	}
	return c.runAsyncCommand(ctx, outbound, func() *pb.DaemonEvent {
		software, err := runSoftwareCommand(ctx, server, cmd)
		if err != nil {
			return commandErrCode(cmdID, errorWords(err), classifyCommandError(err))
		}
		return &pb.DaemonEvent{Event: &pb.DaemonEvent_Result{Result: &pb.CommandResult{
			CommandId: cmdID, Ok: true, Payload: &pb.CommandResult_DaemonSoftware{DaemonSoftware: software},
		}}}
	})
}

func runSoftwareCommand(ctx context.Context, server SoftwareServer, cmd *pb.OrchestratorCommand) (*pb.DaemonSoftware, error) {
	switch cmd.GetCmd().(type) {
	case *pb.OrchestratorCommand_UpdateDaemonSoftware:
		resp, err := server.UpdateDaemonSoftware(ctx, connect.NewRequest(&pb.UpdateDaemonSoftwareRequest{}))
		if err != nil {
			return nil, err
		}
		return resp.Msg.GetSoftware(), nil
	case *pb.OrchestratorCommand_RestartDaemon:
		resp, err := server.RestartDaemon(ctx, connect.NewRequest(&pb.RestartDaemonRequest{}))
		if err != nil {
			return nil, err
		}
		return resp.Msg.GetSoftware(), nil
	default:
		resp, err := server.GetDaemonSoftware(ctx, connect.NewRequest(&pb.GetDaemonSoftwareRequest{}))
		if err != nil {
			return nil, err
		}
		return resp.Msg.GetSoftware(), nil
	}
}
