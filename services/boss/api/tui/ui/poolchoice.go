package ui

// The pool choice shared by the screens that start a Claude agent: the new
// session wizard and the chat picker's new chat. A pool is a set of keys for one
// third-party endpoint; "Anthropic" is the rotating set of the user's Anthropic
// accounts. The main agent runs on one pool and subagents that name no model can
// run on another. In a new session each step's default sends nothing, because a
// session has nothing to inherit but its repo's default subagent pool: "Anthropic
// (rotating)" is the empty main pool (naming the Anthropic pool would bind its
// best key and skip the default-account policy) and "Same as main agent" is the
// empty subagent pool, which in a repo with a default pool is an explicit choice
// that overrides it (poolchoice_repo_default.go). A new chat in an
// existing session has a binding to inherit, so its rows are built from that
// binding instead (poolchoice_chat.go).

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/table"

	"github.com/recurser/boss/internal/domain/display"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
)

const (
	// PoolMainDescription and PoolSubagentDescription head the two pickers.
	PoolMainDescription     = "Choose the pool this agent runs on."
	PoolSubagentDescription = "Choose where subagents that do not name a model run."
	// PoolCompanionDescription heads the only picker a Codex, Antigravity or Grok
	// session has: those agents run on their own account, and the choice is
	// where the Claude subagents they start run.
	PoolCompanionDescription = "Choose where this agent's Claude subagents run."
	// PoolRepoSubagentDescription heads a repo's default subagent pool picker.
	PoolRepoSubagentDescription = "Choose where new sessions in this repo run subagents that do not name a model."

	poolLabelMainAnthropic     = "Anthropic (rotating)"
	poolLabelSubagentSame      = "Same as main agent"
	poolLabelSubagentAnthropic = "Anthropic"
	poolLabelCompanionDefault  = "Anthropic (default)"
	poolLabelRepoSubagentNone  = "None (same as main agent)"

	// ClaudeAgentName is the only agent whose sessions can run on a vendor pool.
	ClaudeAgentName = "claude"
)

// companionAgentNames are the agents that are not Claude but start Claude
// subagents (`claude -p`) that can run on a vendor pool.
var companionAgentNames = []string{"codex", "antigravity", "grok"}

// HasClaudeSubagents reports whether an agent other than Claude starts Claude
// subagents of its own. Its session has one pool choice, for those subagents,
// and no main-agent pool: the agent runs on its own account.
func HasClaudeSubagents(agentName string) bool {
	return slices.Contains(companionAgentNames, agentName)
}

// PoolOption is one row of a pool picker.
type PoolOption struct {
	// Value is what the request carries; in a new session "" carries nothing.
	Value string
	// Inherit marks a default row: it carries nothing, so a new chat follows its
	// session and a new session its repo's default subagent pool. Every other
	// row of a chat, and of a session in a repo with such a default, carries
	// Value, even when empty.
	Inherit bool
	Label   string
	// Pool is the vendor pool the row stands for, or nil for the Anthropic and
	// "same as main" rows.
	Pool *agentcred.PoolSummary
}

// PoolLister is what loading the vendor pools needs from a client.
type PoolLister interface {
	ListAgentAccounts(context.Context, string, bool) ([]*pb.AgentAccount, error)
	SupportsUpstreamPool(context.Context) (bool, error)
}

// LoadPools lists the vendor pools. It asks the daemon whether it honours a
// pool by name first: an older daemon would list its vendor accounts but ignore
// the request's pool fields, running the agent on Anthropic after the user chose
// a vendor. A daemon that cannot take a pool yields no pools without an error.
func LoadPools(ctx context.Context, c PoolLister) ([]agentcred.PoolSummary, error) {
	pools, _, err := LoadPoolAgentAccounts(ctx, c)
	return pools, err
}

// LoadPoolAgentAccounts is LoadPools with the Claude accounts the pools came from, so
// a new chat can tell which pool its session's main agent runs on.
func LoadPoolAgentAccounts(ctx context.Context, c PoolLister) ([]agentcred.PoolSummary, []*pb.AgentAccount, error) {
	supported, err := c.SupportsUpstreamPool(ctx)
	if err != nil || !supported {
		return nil, nil, err
	}
	accounts, err := c.ListAgentAccounts(ctx, ClaudeAgentName, false)
	if err != nil {
		return nil, nil, err
	}
	return models.SummarizeAgentAccountPools(accounts, time.Now()), accounts, nil
}

func vendorPoolOptions(pools []agentcred.PoolSummary, skip string) []PoolOption {
	var opts []PoolOption
	for i := range pools {
		p := &pools[i]
		if p.Name != skip {
			opts = append(opts, PoolOption{Value: p.Name, Label: p.Name, Pool: p})
		}
	}
	return opts
}

func sortPoolOptions(opts []PoolOption) {
	slices.SortStableFunc(opts, func(a, b PoolOption) int {
		return strings.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label))
	})
}

// MainPoolOptions lists the pools the main agent can run on: Anthropic, the
// default, first, then the vendor pools alphabetically.
func MainPoolOptions(pools []agentcred.PoolSummary) []PoolOption {
	vendors := vendorPoolOptions(pools, "")
	sortPoolOptions(vendors)
	return append([]PoolOption{{Value: "", Label: poolLabelMainAnthropic}}, vendors...)
}

// SubagentPoolOptions lists where subagents can run: the default first, then
// Anthropic and the vendor pools alphabetically. Without a repo default the first
// row is "Same as main agent" and carries nothing. With one (see
// repoDefaultLead) it is "Repo default (...)" and an explicit "Same as main
// agent" follows. The main agent's own pool is left out, because "same as main
// agent" already means it and the daemon refuses a subagent pool equal to the
// main one.
func SubagentPoolOptions(pools []agentcred.PoolSummary, mainPool, repoDefault string) []PoolOption {
	var opts []PoolOption
	if mainPool != "" {
		opts = append(opts, PoolOption{Value: models.AnthropicPool, Label: poolLabelSubagentAnthropic})
	}
	opts = append(opts, vendorPoolOptions(pools, mainPool)...)
	return withRepoDefaultLead(opts, pools, mainPool, repoDefault, poolLabelSubagentSame)
}

// CompanionPoolOptions lists where a Codex, Antigravity or Grok session's Claude
// subagents can run: Anthropic first, which is what they use without a choice
// and sends nothing, then the vendor pools alphabetically. A repo default
// leads instead, and Anthropic then becomes an explicit row.
func CompanionPoolOptions(pools []agentcred.PoolSummary, repoDefault string) []PoolOption {
	return withRepoDefaultLead(vendorPoolOptions(pools, ""), pools, "", repoDefault, poolLabelCompanionDefault)
}

// RepoSubagentPoolOptions lists the choices for a repo's default subagent pool:
// "None (same as main agent)" first, which sends "" and clears the default, then
// the vendor pools alphabetically. Anthropic is no row of its own: None already
// leaves subagents on the main agent's pool, and the daemon treats "anthropic"
// the same as clearing.
func RepoSubagentPoolOptions(pools []agentcred.PoolSummary) []PoolOption {
	vendors := vendorPoolOptions(pools, "")
	sortPoolOptions(vendors)
	return append([]PoolOption{{Value: "", Label: poolLabelRepoSubagentNone}}, vendors...)
}

// PoolOptionIndex is the row holding value, or the first row when none does.
func PoolOptionIndex(opts []PoolOption, value string) int {
	return max(slices.IndexFunc(opts, func(o PoolOption) bool { return o.Value == value }), 0)
}

// PoolOptionOffered reports whether a row holds value.
func PoolOptionOffered(opts []PoolOption, value string) bool {
	return slices.ContainsFunc(opts, func(o PoolOption) bool { return o.Value == value })
}

// PoolPickerContent lays a pool picker out: the pool, then its key count, ready
// keys and health in a muted style, the way `boss account ls` shows them. Rows
// without a vendor pool leave those cells blank. cursor marks the chevron row.
func PoolPickerContent(opts []PoolOption, cursor int) ([]ResponsiveColumn, []table.Row) {
	names := make([]string, len(opts))
	keys := make([]string, len(opts))
	ready := make([]string, len(opts))
	health := make([]string, len(opts))
	for i, o := range opts {
		names[i] = o.Label
		if o.Pool != nil {
			keys[i] = strconv.Itoa(o.Pool.Keys)
			ready[i] = strconv.Itoa(o.Pool.Ready)
			health[i] = o.Pool.Health
		}
	}
	col := func(title string, values []string, capWidth, priority int) ResponsiveColumn {
		return ResponsiveColumn{Col: table.Column{Title: title, Width: display.MaxColWidth(title, values, capWidth) + TableColumnSep}, Priority: priority, MinWidth: 1}
	}
	cols := []ResponsiveColumn{
		{Col: CursorColumn, Priority: 0, MinWidth: 1},
		col("POOL", names, 32, 0),
		col("KEYS", keys, 0, 2),
		col("READY", ready, 0, 3),
		col("HEALTH", health, 0, 1),
	}
	rows := make([]table.Row, len(opts))
	for i := range opts {
		indicator := ""
		if i == cursor {
			indicator = CursorChevron
		}
		rows[i] = table.Row{indicator, names[i], mutedCell(keys[i]), mutedCell(ready[i]), mutedCell(health[i])}
	}
	return cols, rows
}

// PoolPickerTable lays a pool picker out as a table fitted to avail columns,
// with the cursor on row cursor.
func PoolPickerTable(opts []PoolOption, cursor, avail int) Table {
	rcols, rows := PoolPickerContent(opts, cursor)
	fitted := FitColumnsIndexed(rcols, avail)
	cols := FittedColumns(fitted)
	projected := make([]table.Row, len(rows))
	for i, row := range rows {
		projected[i] = ProjectRow(fitted, row)
	}
	t := NewBossTable(cols, projected, len(opts)+1)
	t.SetCursor(cursor)
	t.SetWidth(ColumnsWidth(cols))
	return t
}

func mutedCell(s string) string {
	if s == "" {
		return ""
	}
	return StyleSubtle.Render(s)
}
