package upstream

import (
	"context"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// MergeOrderServer is the part of the daemon's server that orders and merges a
// repository's ready pull requests.
type MergeOrderServer interface {
	GetMergeOrder(context.Context, *connect.Request[pb.GetMergeOrderRequest]) (*connect.Response[pb.GetMergeOrderResponse], error)
	RunMergeOrder(context.Context, *connect.Request[pb.RunMergeOrderRequest]) (*connect.Response[pb.RunMergeOrderResponse], error)
}

func (c *StreamClient) dispatchMergeOrder(ctx context.Context, cmdID string, cmd *pb.OrchestratorCommand, outbound chan<- *pb.DaemonEvent) *pb.DaemonEvent {
	var server MergeOrderServer
	if adapter, ok := c.commandHandler.(*CommandHandlerAdapter); ok {
		server, _ = adapter.Commands.(MergeOrderServer)
	}
	if server == nil {
		return commandErr(cmdID, "merge order commands not wired")
	}
	return c.dispatchReadCommand(ctx, cmdID, outbound, func() (*pb.CommandResult, error) {
		out, err := runMergeOrderCommand(ctx, server, cmd)
		return &pb.CommandResult{Payload: &pb.CommandResult_MergeOrder{MergeOrder: out}}, err
	}, classifyCommandError)
}

func runMergeOrderCommand(ctx context.Context, server MergeOrderServer, cmd *pb.OrchestratorCommand) (*pb.GetMergeOrderResponse, error) {
	if run := cmd.GetRunMergeOrder(); run != nil {
		resp, err := server.RunMergeOrder(ctx, connect.NewRequest(&pb.RunMergeOrderRequest{
			RepoId: run.GetRepoId(), Picks: run.GetPicks(), ShouldStop: run.GetShouldStop(),
		}))
		if err != nil {
			return nil, err
		}
		return &pb.GetMergeOrderResponse{Order: resp.Msg.GetOrder()}, nil
	}
	resp, err := server.GetMergeOrder(ctx, connect.NewRequest(&pb.GetMergeOrderRequest{RepoId: cmd.GetGetMergeOrder().GetRepoId()}))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}
