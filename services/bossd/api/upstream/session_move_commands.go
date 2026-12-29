package upstream

import (
	"context"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// SessionMoveServer is the part of the daemon's server that moves sessions
// between the person's computers.
type SessionMoveServer interface {
	CheckSessionMoves(context.Context, *connect.Request[pb.CheckSessionMovesRequest]) (*connect.Response[pb.CheckSessionMovesResponse], error)
	MoveSessionToComputer(context.Context, *connect.Request[pb.MoveSessionToComputerRequest]) (*connect.Response[pb.MoveSessionToComputerResponse], error)
	AnswerPeer(context.Context, *pb.PeerMessage) (*pb.PeerMessage, error)
}

func (c *StreamClient) dispatchSessionMove(ctx context.Context, cmdID string, cmd *pb.OrchestratorCommand, outbound chan<- *pb.DaemonEvent) *pb.DaemonEvent {
	var server SessionMoveServer
	if adapter, ok := c.commandHandler.(*CommandHandlerAdapter); ok {
		server, _ = adapter.Commands.(SessionMoveServer)
	}
	if server == nil {
		return commandErr(cmdID, "session move commands not wired")
	}
	return c.dispatchReadCommand(ctx, cmdID, outbound, func() (*pb.CommandResult, error) {
		return runSessionMoveCommand(ctx, server, cmd)
	}, classifyCommandError)
}

func runSessionMoveCommand(ctx context.Context, server SessionMoveServer, cmd *pb.OrchestratorCommand) (*pb.CommandResult, error) {
	switch kind := cmd.GetCmd().(type) {
	case *pb.OrchestratorCommand_PeerMessage:
		answer, err := server.AnswerPeer(ctx, kind.PeerMessage)
		return &pb.CommandResult{Payload: &pb.CommandResult_PeerMessage{PeerMessage: answer}}, err
	case *pb.OrchestratorCommand_CheckSessionMoves:
		resp, err := server.CheckSessionMoves(ctx, connect.NewRequest(&pb.CheckSessionMovesRequest{
			TargetDaemonId: kind.CheckSessionMoves.GetTargetDaemonId(), SessionIds: kind.CheckSessionMoves.GetSessionIds(),
		}))
		if err != nil {
			return nil, err
		}
		return &pb.CommandResult{Payload: &pb.CommandResult_CheckSessionMoves{CheckSessionMoves: resp.Msg}}, nil
	default:
		resp, err := server.MoveSessionToComputer(ctx, connect.NewRequest(&pb.MoveSessionToComputerRequest{
			SessionId: cmd.GetTransfer().GetSessionId(), TargetDaemonId: cmd.GetTransfer().GetTargetDaemonId(),
		}))
		if err != nil {
			return nil, err
		}
		return &pb.CommandResult{Payload: &pb.CommandResult_Session{Session: resp.Msg.GetSession()}}, nil
	}
}
