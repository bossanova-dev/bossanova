package cloudrpc

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func (c *RemoteClient) OpenSetupPR(context.Context, string, []string) (*pb.OpenSetupPRResponse, error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("setup PR is local only"))
}
