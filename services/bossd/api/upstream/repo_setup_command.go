package upstream

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// RepoSetupCommands reads the effective repository setup for a stream command.
type RepoSetupCommands interface {
	GetRepoSetup(ctx context.Context, repoID string) (*pb.GetRepoSetupResponse, error)
}

type repoSetupServer interface {
	GetRepoSetup(context.Context, *connect.Request[pb.GetRepoSetupRequest]) (*connect.Response[pb.GetRepoSetupResponse], error)
}

func (a *CommandHandlerAdapter) GetRepoSetup(ctx context.Context, repoID string) (*pb.GetRepoSetupResponse, error) {
	srv, ok := a.Commands.(repoSetupServer)
	if !ok {
		return nil, errors.New("get_repo_setup: command server not wired")
	}
	resp, err := srv.GetRepoSetup(ctx, connect.NewRequest(&pb.GetRepoSetupRequest{RepoId: repoID}))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (c *StreamClient) dispatchGetRepoSetup(ctx context.Context, cmdID string, req *pb.GetRepoSetupCommand, outbound chan<- *pb.DaemonEvent) *pb.DaemonEvent {
	handler, ok := c.commandHandler.(RepoSetupCommands)
	if !ok {
		return commandErr(cmdID, "repo setup commands not wired")
	}
	return c.dispatchReadCommand(ctx, cmdID, outbound, func() (*pb.CommandResult, error) {
		out, err := handler.GetRepoSetup(ctx, req.GetRepoId())
		return &pb.CommandResult{Payload: &pb.CommandResult_GetRepoSetup{GetRepoSetup: out}}, err
	}, classifyCommandError)
}

func (c *StreamClient) dispatchGetRepo(ctx context.Context, cmdID string, req *pb.GetRepoCommand, outbound chan<- *pb.DaemonEvent) *pb.DaemonEvent {
	if c.commandHandler == nil {
		return commandErr(cmdID, "command handler not wired")
	}
	return c.runAsyncCommand(ctx, outbound, func() *pb.DaemonEvent {
		out, err := c.commandHandler.GetRepo(ctx, req.GetRepoId())
		if err != nil {
			return commandErrCode(cmdID, err.Error(), classifyCommandError(err))
		}
		return &pb.DaemonEvent{Event: &pb.DaemonEvent_Result{Result: &pb.CommandResult{
			CommandId: cmdID, Ok: true,
			Payload: &pb.CommandResult_GetRepo{GetRepo: out},
		}}}
	})
}
