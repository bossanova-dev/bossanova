package daemonrpc

import (
	"context"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"

	"github.com/recurser/boss/internal/adapter/rpcerror"
	"github.com/recurser/boss/internal/domain/rpc"
)

func (c *LocalClient) WatchSessions(ctx context.Context) (rpc.WatchSessionsStream, error) {
	stream, err := c.rpc.WatchSessions(ctx, connect.NewRequest(&pb.WatchSessionsRequest{}))
	if err != nil {
		return nil, rpcerror.WrapError(mapClientErr(err))
	}
	return &localWatchSessionsStream{stream: stream}, nil
}

type localWatchSessionsStream struct {
	stream *connect.ServerStreamForClient[pb.WatchSessionsResponse]
}

func (s *localWatchSessionsStream) Receive() bool                  { return s.stream.Receive() }
func (s *localWatchSessionsStream) Msg() *pb.WatchSessionsResponse { return s.stream.Msg() }
func (s *localWatchSessionsStream) Err() error {
	return rpcerror.WrapError(mapClientErr(s.stream.Err()))
}
func (s *localWatchSessionsStream) Close() error {
	return rpcerror.WrapError(mapClientErr(s.stream.Close()))
}
