package ui

// The pool rows of a new chat in an existing session. Unlike a new session, a
// chat has a binding to inherit: unset pool and subagent_pool fields follow the
// session, and an explicit empty subagent_pool means the chat's own main pool.
// So the default row is named after the session's pool and carries nothing, and
// every other row carries what its label says. A row the request cannot express is
// left out rather than shown with a label that would not hold.

import (
	"slices"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
)

// ChatInherit is what a new chat takes from its session when its own request
// leaves a pool unset.
type ChatInherit struct {
	// MainPool is the vendor pool the session's main agent runs on, "" for
	// Anthropic.
	MainPool string
	// SubagentPool is the session's subagent pool ("anthropic" or a vendor
	// pool), "" for none: its subagents run on the main agent's pool.
	SubagentPool string
}

// InheritedChatPools reads what a new chat of chatAgent inherits from sess. A
// chat on another agent than its session's inherits neither binding, because
// the daemon applies them only to a chat running the session's own agent.
// accounts are the Claude accounts, which say what pool the session's account is
// in.
func InheritedChatPools(sess *pb.Session, accounts []*pb.AgentAccount, chatAgent string) ChatInherit {
	if sess == nil {
		return ChatInherit{}
	}
	if chatAgent == "" {
		chatAgent = sess.GetAgentName()
	}
	if claudeAgentName(chatAgent) != claudeAgentName(sess.GetAgentName()) {
		return ChatInherit{}
	}
	inh := ChatInherit{SubagentPool: sess.GetSubagentPool()}
	if id := sess.GetAccountId(); id != "" {
		for _, a := range accounts {
			if a.GetId() == id {
				inh.MainPool = a.GetUpstreamName()
				break
			}
		}
	}
	return inh
}

func claudeAgentName(name string) string {
	if name == "" {
		return ClaudeAgentName
	}
	return name
}

// sessionPoolOption is the row that follows the session: it is named after the
// session's pool, shows that pool's keys and carries nothing.
func sessionPoolOption(pools []agentcred.PoolSummary, pool string) PoolOption {
	if pool == "" || pool == models.AnthropicPool {
		return PoolOption{Inherit: true, Label: poolLabelSubagentAnthropic}
	}
	o := PoolOption{Inherit: true, Label: pool}
	if i := slices.IndexFunc(pools, func(p agentcred.PoolSummary) bool { return p.Name == pool }); i >= 0 {
		o.Pool = &pools[i]
	}
	return o
}

// ChatMainPoolOptions lists where a new chat's main agent can run: the session's
// own binding first, which carries nothing, then the other vendor pools
// alphabetically. Anthropic is a row only through the default, because a chat
// can name Anthropic only as its best key, never as the rotating set, so a row
// labelled "Anthropic (rotating)" would not hold on a session bound to a vendor.
func ChatMainPoolOptions(pools []agentcred.PoolSummary, inh ChatInherit) []PoolOption {
	vendors := vendorPoolOptions(pools, inh.MainPool)
	sortPoolOptions(vendors)
	return append([]PoolOption{sessionPoolOption(pools, inh.MainPool)}, vendors...)
}

// ChatSubagentPoolOptions lists where a new chat's subagents can run, given the
// pool chosen for its main agent ("" keeps the session's). The default row
// follows the session's subagent pool; it is labelled "Same as main agent" only
// when the session has none. When the session's subagent pool would equal the
// chat's main pool the daemon refuses to inherit it, so the default row becomes
// an explicit "Same as main agent". The other rows are explicit, alphabetical,
// and never the main pool.
func ChatSubagentPoolOptions(pools []agentcred.PoolSummary, inh ChatInherit, mainPool string) []PoolOption {
	main := mainPool
	if main == "" {
		main = inh.MainPool
	}
	mainName := main
	if mainName == "" {
		mainName = models.AnthropicPool
	}
	inherited := inh.SubagentPool
	var first PoolOption
	switch inherited {
	case "":
		first = PoolOption{Inherit: true, Label: poolLabelSubagentSame}
	case mainName:
		first = PoolOption{Label: poolLabelSubagentSame}
	default:
		first = sessionPoolOption(pools, inherited)
	}
	var opts []PoolOption
	if inherited != "" && inherited != mainName {
		opts = append(opts, PoolOption{Label: poolLabelSubagentSame})
	}
	if mainName != models.AnthropicPool && inherited != models.AnthropicPool {
		opts = append(opts, PoolOption{Value: models.AnthropicPool, Label: poolLabelSubagentAnthropic})
	}
	for _, o := range vendorPoolOptions(pools, main) {
		if o.Value != inherited {
			opts = append(opts, o)
		}
	}
	sortPoolOptions(opts)
	return append([]PoolOption{first}, opts...)
}

// PoolPick is the choice a pool step has made: nil takes the default row, which
// sends nothing (a new chat follows its session, a new session its repo), and a
// pointer to "" is an explicit empty value.
type PoolPick = *string

// PoolPickIndex is the row a pick stands on, or the default first row.
func PoolPickIndex(opts []PoolOption, pick PoolPick) int {
	return max(slices.IndexFunc(opts, func(o PoolOption) bool { return poolPickRowIs(o, pick) }), 0)
}

// PoolPickOffered reports whether a row stands for pick.
func PoolPickOffered(opts []PoolOption, pick PoolPick) bool {
	return slices.ContainsFunc(opts, func(o PoolOption) bool { return poolPickRowIs(o, pick) })
}

func poolPickRowIs(o PoolOption, pick PoolPick) bool {
	if pick == nil {
		return o.Inherit
	}
	return !o.Inherit && o.Value == *pick
}

// PoolPickOf is the pick a row makes: nil for the default row, else a copy of
// its value.
func PoolPickOf(o PoolOption) PoolPick {
	if o.Inherit {
		return nil
	}
	v := o.Value
	return &v
}
