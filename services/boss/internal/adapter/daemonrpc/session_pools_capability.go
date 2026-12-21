package daemonrpc

import (
	"context"

	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/daemoncaps"
)

// requireSessionPools probes the daemon when a request names a main-agent or
// subagent pool. A daemon without the capability drops those fields, so the
// session would start on the default Anthropic pool (or a switch would take the
// request for a main account switch to the system default) without saying so.
// A request that names no pool needs no probe.
func (c *LocalClient) requireSessionPools(ctx context.Context, named bool) error {
	if !named {
		return nil
	}
	if err := daemoncaps.Require(ctx, c.rpc, daemoncaps.SessionPools); err != nil {
		return rpcerror.WrapError(err)
	}
	return nil
}

func createNamesPool(req *pb.CreateSessionRequest) bool {
	return req.Pool != nil || req.SubagentPool != nil
}

func recordChatNamesPool(req *pb.RecordChatRequest) bool {
	return req.Pool != nil || req.SubagentPool != nil
}

func switchNamesPool(req *pb.SwitchSessionAgentAccountRequest) bool {
	return req.SubagentPool != nil
}
