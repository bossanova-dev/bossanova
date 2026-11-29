package cloudrpc

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func (c *RemoteClient) SetSetupCheckDecision(_ context.Context, _ *pb.SetSetupCheckDecisionRequest) (*pb.SetSetupCheckDecisionResponse, error) {
	return nil, rpcerror.WrapError(connect.NewError(connect.CodeUnimplemented, errors.New("setup decisions are host-local; run boss init decline on the host")))
}
