package account

import (
	"fmt"
	"sort"
	"strings"

	"github.com/recurser/bossalib/models"
)

// AnthropicSubagentModel is the model id a session whose main agent runs on a
// third-party pool stamps on its no-model subagents when they should run on
// Anthropic. Such a session's own tiers resolve to the vendor's ids
// (ANTHROPIC_DEFAULT_*_MODEL), so no main request carries a claude- id and this
// one marks subagent traffic exactly. It is a full id, which Claude Code sends
// unchanged and Anthropic serves.
const AnthropicSubagentModel = "claude-sonnet-5-5"

// SubagentRequest is what a subagent-pool choice is checked against.
type SubagentRequest struct {
	// Agent is the agent the session or chat runs; "" is claude.
	Agent string
	// MainPool is the pool the main agent runs on: a third-party upstream name,
	// or "" or models.AnthropicPool for Anthropic.
	MainPool string
	// MainModels are the model ids the main agent's requests can carry when its
	// pool is third-party: the pool's model-map values. Unused for Anthropic.
	MainModels []string
	// MainModel is the model id the operator asked the main agent to run, as
	// given on the request ("" when none was). Claude Code sends it unchanged on
	// every main request, whatever the pool's model map says, so it counts as one
	// more id the subagent model must differ from. Only what the request carries
	// is known here: a model changed inside the pane at runtime (/model) is
	// invisible, and no runtime detector backs this check.
	MainModel string
	// Pool is the requested subagent pool. "" asks for none.
	Pool string
	// PoolModel is the id the subagent pool stamps on its subagents' requests:
	// its model map's default, or AnthropicSubagentModel for Anthropic.
	PoolModel string
	// KnownPools are the third-party pools that have at least one account.
	KnownPools []string
}

// ValidateSubagentPool refuses a subagent-pool choice that cannot route. The
// proxy tells a subagent request from a main one by an exact match on the
// model id, so a pool whose id the main agent can also send would capture the
// main agent's requests. The returned text is shown to the operator as is.
func ValidateSubagentPool(req SubagentRequest) error {
	if req.Pool == "" {
		return nil
	}
	if agent := req.Agent; agent != "" && agent != "claude" {
		return fmt.Errorf("a subagent pool is only for Claude sessions; this one runs %s, which has no subagent model setting", agent)
	}
	main := normalizePool(req.MainPool)
	if req.Pool == main {
		return fmt.Errorf("%s is already the main agent's pool; leave the subagent pool unset to run subagents on it", poolLabel(main))
	}
	if req.Pool != models.AnthropicPool && !contains(req.KnownPools, req.Pool) {
		return fmt.Errorf("no pool named %q; existing pools: %s", req.Pool, strings.Join(existingPools(req.KnownPools), ", "))
	}
	if req.PoolModel == "" {
		return fmt.Errorf("pool %s has no default model id to mark its subagents' requests", req.Pool)
	}
	if req.MainModel != "" && req.MainModel == req.PoolModel {
		return fmt.Errorf("pool %s serves model %q, which is also the model the main agent was asked to run, so subagent requests could not be told apart", req.Pool, req.PoolModel)
	}
	if main == models.AnthropicPool {
		if strings.HasPrefix(strings.ToLower(req.PoolModel), "claude-") {
			return fmt.Errorf("pool %s serves model %q, which the main agent's Anthropic requests can also carry, so subagent requests could not be told apart", req.Pool, req.PoolModel)
		}
		return nil
	}
	if contains(req.MainModels, req.PoolModel) {
		return fmt.Errorf("pool %s serves model %q, which the main agent's pool %s also serves, so subagent requests could not be told apart", req.Pool, req.PoolModel, main)
	}
	return nil
}

func normalizePool(pool string) string {
	if pool == "" {
		return models.AnthropicPool
	}
	return pool
}

func poolLabel(pool string) string {
	if pool == models.AnthropicPool {
		return "anthropic"
	}
	return "pool " + pool
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// existingPools lists every pool a subagent can run on, sorted, anthropic last.
func existingPools(known []string) []string {
	out := append([]string(nil), known...)
	sort.Strings(out)
	return append(out, models.AnthropicPool)
}
