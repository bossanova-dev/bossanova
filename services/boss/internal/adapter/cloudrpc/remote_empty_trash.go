package cloudrpc

import (
	"context"
	"strings"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/proto"
)

func emptyTrashTargets(daemons []*pb.DaemonInfo) ([]string, error) {
	capHint := min(len(daemons), maxViewerCommandSignatures)
	seen := make(map[string]struct{}, capHint)
	targets := make([]string, 0, capHint)
	for _, d := range daemons {
		if !d.GetOnline() {
			continue
		}
		daemonID := strings.TrimSpace(d.GetDaemonId())
		if daemonID == "" {
			continue
		}
		if _, dup := seen[daemonID]; dup {
			continue
		}
		seen[daemonID] = struct{}{}
		if len(targets) >= maxViewerCommandSignatures {
			return nil, errTooManyViewerTargets()
		}
		targets = append(targets, daemonID)
	}
	return targets, nil
}

func (c *RemoteClient) emptyTrash(ctx context.Context, req *pb.EmptyTrashRequest) (int32, error) {
	listResp, err := c.rpc.ListDaemons(ctx, connect.NewRequest(&pb.ListDaemonsRequest{}))
	if err != nil {
		return 0, rpcerror.WrapError(err)
	}
	targets, err := emptyTrashTargets(listResp.Msg.GetDaemons())
	if err != nil {
		return 0, rpcerror.WrapError(err)
	}
	if len(targets) == 0 {
		return 0, nil
	}
	olderThan := req.GetOlderThan()
	var total int32
	var succeeded int
	var firstErr error
	for _, daemonID := range targets {
		resp, err := c.rpc.ProxyEmptyTrash(ctx, connect.NewRequest(&pb.ProxyEmptyTrashRequest{
			DaemonId:  proto.String(daemonID),
			OlderThan: olderThan,
		}))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		succeeded++
		total += resp.Msg.GetDeletedCount()
	}
	if succeeded == 0 && firstErr != nil {
		return 0, rpcerror.WrapError(firstErr)
	}
	return total, nil
}
