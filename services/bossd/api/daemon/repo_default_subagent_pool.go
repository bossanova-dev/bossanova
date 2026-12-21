package server

import (
	"context"
	"fmt"
	"strings"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

// A repo's default subagent pool is the pool new sessions send their no-model
// subagents to when the create request does not choose one. It is a default,
// so it never blocks a session: when it cannot be applied the session is
// created without a pool. A pool the request names itself keeps the strict
// refuse-on-error behavior.

// validDefaultSubagentPool returns the value to store for a requested default:
// "" and "anthropic" both clear it (Anthropic is where subagents run with no
// choice), any other name must be an upstream pool this daemon has.
func (s *Server) validDefaultSubagentPool(ctx context.Context, requested string) (string, error) {
	pool := strings.TrimSpace(requested)
	if pool == "" || pool == models.AnthropicPool {
		return "", nil
	}
	members, err := s.upstreamPoolMembers(ctx)
	if err != nil {
		return "", err
	}
	if _, ok := members[pool]; !ok {
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("default_subagent_pool: %w", unknownSubagentPoolError(pool, members)))
	}
	return pool, nil
}

// resolveNewSessionSubagent binds the subagent pool of a new session. A pool
// the request names, including the empty "same pool as the main agent", is
// honored exactly. A request that names none gets the repo's default pool,
// when the session's agent can use one.
func (s *Server) resolveNewSessionSubagent(ctx context.Context, repo *domain.Repo, agentName, accountID string, msg *pb.CreateSessionRequest) (models.SubagentBinding, error) {
	if msg.SubagentPool != nil {
		return s.resolveSessionSubagentPool(ctx, agentName, accountID, msg.GetSubagentPool(), msg.GetModel())
	}
	return s.repoDefaultSubagentBinding(ctx, repo, agentName, accountID, msg.GetModel()), nil
}

// DefaultSubagentBinding is the repo's default subagent pool as a binding for a
// session an unattended creator (cron, dependabot, epic) is about to insert. It
// never fails: an unknown repo, no default, or a default that cannot be applied
// yields the zero binding, so the session runs on the main agent's pool.
func (s *Server) DefaultSubagentBinding(ctx context.Context, repoID, agentName, mainAccountID, model string) models.SubagentBinding {
	repo, err := s.repos.Get(ctx, repoID)
	if err != nil {
		s.logger.Warn().Err(err).Str("repo_id", repoID).
			Msg("repo default subagent pool not applied; repo lookup failed")
		return models.SubagentBinding{}
	}
	return s.repoDefaultSubagentBinding(ctx, repo, agentName, mainAccountID, model)
}

// repoDefaultSubagentBinding applies repo's default pool for a session of
// agentName on mainAccountID. Failing to bind a default is logged, never
// returned: it is a default, not a request.
func (s *Server) repoDefaultSubagentBinding(ctx context.Context, repo *domain.Repo, agentName, mainAccountID, model string) models.SubagentBinding {
	pool := repo.DefaultSubagentPool
	if pool == "" || !agentTakesSubagentPool(agentName) {
		return models.SubagentBinding{}
	}
	binding, err := s.resolveSessionSubagentPool(ctx, agentName, mainAccountID, pool, model)
	if err != nil {
		s.logger.Warn().Err(err).Str("repo_id", repo.ID).Str("pool", pool).Str("agent", agentName).
			Msg("repo default subagent pool not applied; creating the session without a subagent pool")
		return models.SubagentBinding{}
	}
	return binding
}

func agentTakesSubagentPool(agentName string) bool {
	return agentName == string(domain.AgentAccountProviderClaude) || isCompanionPoolAgent(agentName)
}
