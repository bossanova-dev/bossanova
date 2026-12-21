package models

import (
	"time"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// SummarizeAgentAccountPools rolls the third-party accounts among accounts into one
// summary per pool, so every surface that lists accounts (the CLI, the MCP
// list_accounts tool, later the TUI) shows the same key counts and health. An
// Anthropic account carries no pool name and is skipped; the result is empty
// when no third-party account is listed. It reads listing metadata only; no
// key is ever on an account row.
func SummarizeAgentAccountPools(accounts []*pb.AgentAccount, now time.Time) []agentcred.PoolSummary {
	members := make([]agentcred.PoolMember, 0, len(accounts))
	for _, a := range accounts {
		if a.GetUpstreamName() == "" {
			continue
		}
		m := agentcred.PoolMember{
			Name:        a.GetUpstreamName(),
			BaseURL:     a.GetUpstreamBaseUrl(),
			Active:      a.GetStatus() == agentAccountStatusActive,
			HealthOK:    a.GetHealth() == agentAccountHealthOK,
			AuthInvalid: a.GetAuthCheck().GetOutcome() == agentAccountAuthCheckInvalid,
		}
		if ts := a.GetCooldownUntil(); ts != nil {
			m.CooldownUntil = ts.AsTime()
		}
		members = append(members, m)
	}
	return agentcred.SummarizePools(members, now)
}

// The wire values mirror services/bossd/internal/domain, which this module
// cannot import; the daemon writes them.
const (
	agentAccountStatusActive     = "active"
	agentAccountHealthOK         = "ok"
	agentAccountAuthCheckInvalid = "auth_invalid"
)
