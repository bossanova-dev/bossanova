package newsession

import (
	"context"

	"github.com/recurser/boss/internal/domain/rpc"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// Client supplies the operations used by the new-session wizard.
type Client interface {
	ListRepos(context.Context) ([]*pb.Repo, error)
	ListAgents(context.Context) ([]rpc.AgentInfo, error)
	// ListAgentAccounts and SupportsUpstreamPool feed the pool step: the vendor
	// pools to offer, and whether the daemon honours a pool named on a create.
	ListAgentAccounts(context.Context, string, bool) ([]*pb.AgentAccount, error)
	SupportsUpstreamPool(context.Context) (bool, error)
	ListRepoPRs(context.Context, string) ([]*pb.PRSummary, error)
	ListTrackerIssues(context.Context, string, string, string) ([]*pb.TrackerIssue, error)
	CreateSession(context.Context, *pb.CreateSessionRequest) (rpc.CreateSessionStream, error)
	WatchSessionSetup(context.Context, string) (rpc.WatchSessionSetupStream, error)
}
