package cloudrpc

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func (c *RemoteClient) MarkSetupChecksReviewed(_ context.Context, _ *pb.MarkSetupChecksReviewedRequest) (*pb.MarkSetupChecksReviewedResponse, error) {
	return nil, rpcerror.WrapError(connect.NewError(connect.CodeUnimplemented, errors.New("setup reviews are host-local; run boss init check --mark-reviewed on the host")))
}
