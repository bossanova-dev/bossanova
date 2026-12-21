package bossmcp

import (
	"time"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
)

// accountListResult is what list_accounts returns: the accounts, and one
// summary per third-party pool with its key count and rolled-up health. No
// field carries a credential.
type accountListResult struct {
	Accounts []*pb.AgentAccount      `json:"accounts"`
	Pools    []agentcred.PoolSummary `json:"pools"`
	// Presets is the table add_account's preset and model fields draw on, with
	// each preset's curated model list, default first.
	Presets []agentcred.UpstreamPreset `json:"presets"`
}

// accountPools summarizes the listed accounts' pools. It is never nil, so the
// field is always an array.
func accountPools(accounts []*pb.AgentAccount, now time.Time) []agentcred.PoolSummary {
	pools := models.SummarizeAgentAccountPools(accounts, now)
	if pools == nil {
		pools = []agentcred.PoolSummary{}
	}
	return pools
}

func newAccountListResult(accounts []*pb.AgentAccount, now time.Time) accountListResult {
	return accountListResult{Accounts: accounts, Pools: accountPools(accounts, now), Presets: agentcred.UpstreamPresets()}
}
