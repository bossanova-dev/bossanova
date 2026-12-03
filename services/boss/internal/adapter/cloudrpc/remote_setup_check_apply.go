package cloudrpc

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func (c *RemoteClient) ApplySetupCheck(context.Context, *pb.ApplySetupCheckRequest) (*pb.ApplySetupCheckResponse, error) {
	return nil, rpcerror.WrapError(connect.NewError(connect.CodeUnimplemented, errors.New("setup fixes are host-local; run boss init apply on the host")))
}
