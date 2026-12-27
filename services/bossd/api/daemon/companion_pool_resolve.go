package server

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

// A Codex, Antigravity or Grok session runs Claude children (claude -p) of its own, so
// its subagent pool names where those children run: every child request goes to
// the pool, with no model-id routing, because the whole Claude process is on it.
// The choice is the session's subagent pool, stored as the pool name alone; the
// account in the pool is the companion proxy token's binding, which follows
// rotation (session.ApplyCompanionProxyEnv). A Claude session's subagent pool
// is resolveSubagentBinding.

// companionPoolAgents are the agents whose spawn can carry a pool for their
// Claude children.
var companionPoolAgents = []string{
	string(domain.AgentAccountProviderCodex),
	string(domain.AgentAccountProviderAntigravity),
	string(domain.AgentAccountProviderGrok),
}

func isCompanionPoolAgent(agentName string) bool {
	for _, a := range companionPoolAgents {
		if agentName == a {
			return true
		}
	}
	return false
}

// resolveSessionSubagentPool binds the subagent pool a new session asked for,
// whatever agent it runs: a Claude session's no-model subagents, or a Codex,
// Antigravity or Grok session's Claude children. The zero binding means no pool.
func (s *Server) resolveSessionSubagentPool(ctx context.Context, agentName, mainAccountID, pool, model string) (models.SubagentBinding, error) {
	switch {
	case pool == "", agentName == string(domain.AgentAccountProviderClaude):
		return s.resolveSubagentBinding(ctx, agentName, mainAccountID, pool, model)
	case isCompanionPoolAgent(agentName):
		return s.resolveCompanionPool(ctx, agentName, pool)
	}
	return models.SubagentBinding{}, connect.NewError(connect.CodeInvalidArgument,
		fmt.Errorf("a subagent pool is only for Claude, Codex, Antigravity and Grok sessions; this one runs %s", agentName))
}

// resolveCompanionPool validates the pool a non-Claude session's Claude children
// should run on and returns it as a binding with no account: the pool must exist
// and have a key that is usable now, so a typo or an empty pool is refused
// before a session is created. "anthropic" is what the children use without a
// choice, so it is accepted as no binding.
func (s *Server) resolveCompanionPool(ctx context.Context, agentName, pool string) (models.SubagentBinding, error) {
	if pool == models.AnthropicPool {
		return models.SubagentBinding{}, nil
	}
	if s.accounts == nil || s.resolver == nil {
		return models.SubagentBinding{}, connect.NewError(connect.CodeFailedPrecondition,
			errors.New("no account registry is configured, so a subagent pool cannot be chosen"))
	}
	if s.lifecycle != nil && !s.lifecycle.CompanionProxyAvailable() {
		return models.SubagentBinding{}, connect.NewError(connect.CodeFailedPrecondition,
			fmt.Errorf("a %s session's Claude children reach pool %s only through the failover proxy, which is off or not listening", agentName, pool))
	}
	members, err := s.upstreamPoolMembers(ctx)
	if err != nil {
		return models.SubagentBinding{}, err
	}
	if _, ok := members[pool]; !ok {
		return models.SubagentBinding{}, connect.NewError(connect.CodeInvalidArgument, unknownSubagentPoolError(pool, members))
	}
	if _, err := s.pickPoolAccount(ctx, pool, string(domain.AgentAccountProviderClaude), ""); err != nil {
		return models.SubagentBinding{}, err
	}
	return models.SubagentBinding{Pool: pool}, nil
}
