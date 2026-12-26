package setupcheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type Harness struct {
	Suffix string
	Name   string
	File   string
	Runner string
}

var Harnesses = []Harness{
	{"claude-code", "Claude Code", ".mcp.json", "claude"},
	{"codex", "Codex", ".codex/config.toml", "codex"},
}

type HarnessFact struct {
	BaseFound       bool
	BaseData        []byte
	ReadError       string
	WorkingDeclared bool
}

type TrackerFacts struct {
	MCPServer  string
	BaseBranch string
	Harnesses  map[string]HarnessFact
	Inventory  TrackerInventory
	// Teams holds one inventory for each Linear team the checkout lists. It is
	// empty for a one-team repository, which Inventory describes.
	Teams []TeamInventory
}

// MCPDeclared mirrors the CLI cron preflight's harness-name matching.
func MCPDeclared(file string, data []byte, server string) (bool, error) {
	want := normalizeMCPName(server)
	if file == ".mcp.json" {
		var parsed struct {
			MCPServers map[string]json.RawMessage `json:"mcpServers"`
		}
		if err := json.Unmarshal(data, &parsed); err != nil {
			return false, err
		}
		for key := range parsed.MCPServers {
			if normalizeMCPName(key) == want {
				return true, nil
			}
		}
	} else {
		for _, m := range codexMCPTable.FindAllSubmatch(data, -1) {
			if normalizeMCPName(string(bytes.Join([][]byte{m[2], m[3], m[4]}, nil))) == want {
				return true, nil
			}
		}
	}
	return false, nil
}

func normalizeMCPName(s string) string {
	return strings.NewReplacer("-", "", "_", "").Replace(strings.ToLower(strings.TrimSpace(s)))
}

var codexMCPTable = regexp.MustCompile(`(?m)^\s*\[\s*mcp_servers\.("([^"]+)"|'([^']+)'|([A-Za-z0-9_-]+))\s*\]`)

func trackerChecks() []Check {
	checks := make([]Check, 0, len(Harnesses))
	for _, h := range Harnesses {
		checks = append(checks, Check{
			ID:             "tracker-mcp-" + h.Suffix,
			Area:           AreaTracker,
			Title:          "Tracker MCP declared for " + h.Name,
			AddedInVersion: "v1.212.0",
		})
	}
	checks = append(checks,
		Check{ID: "tracker-states", Area: AreaTracker, Title: "Tracker workflow states exist", AddedInVersion: "v1.212.0"},
		Check{IsAnswerRequired: true, ID: "tracker-labels", Area: AreaTracker, Title: "Tracker pipeline labels exist", AddedInVersion: "v1.212.0"},
	)
	return checks
}

func evaluateTrackerMCP(c Check, f Facts) Result {
	r := baseResult(c)
	if !f.RepoRegistered || f.RepoUnreadable != "" {
		r.Status = StatusBlocked
		r.Evidence = nonEmpty(f.RepoUnreadable, "checkout is not registered with bossd")
		r.Recommendation = "Register the repository before checking its tracker."
		r.Fix = commandFix(registerRepoCommand(f.WorkspacePath))
		return r
	}
	if f.Repo.ResolverError != "" {
		r.Status = StatusBlocked
		r.Evidence = "skill-config resolver: " + f.Repo.ResolverError
		r.Recommendation = "Repair the skill-config resolver and re-run boss init check."
		r.Fix = agentTaskFix("Inspect Node.js and .boss-skills.json resolver errors for repository " + f.RepoID + ".")
		return r
	}
	if f.Repo.Tracker == "github" {
		r.Status = StatusOK
		r.Evidence = "GitHub tracker uses gh and needs no MCP server"
		return r
	}
	if strings.TrimSpace(f.Tracker.MCPServer) == "" {
		r.Status = StatusBlocked
		r.Evidence = "no tracker MCP server is configured; see tracker-chosen"
		r.Recommendation = "Choose the tracker MCP server with boss init."
		r.Fix = commandFix("boss init")
		return r
	}
	for _, h := range Harnesses {
		if c.ID == "tracker-mcp-"+h.Suffix {
			return evaluateHarnessMCP(c, f, h)
		}
	}
	return r
}

func evaluateHarnessMCP(c Check, f Facts, h Harness) Result {
	r := baseResult(c)
	fact, read := f.Tracker.Harnesses[h.Suffix]
	if !read && f.Tracker.BaseBranch != "" {
		fact.ReadError = "base-branch file reader unavailable"
	}
	ref := "origin/" + f.Tracker.BaseBranch
	if f.Tracker.BaseBranch == "" {
		r.Status = StatusBlocked
		r.Evidence = "repository has no default base branch"
		r.Recommendation = "Configure the repository's default base branch before checking its harness declaration."
		r.Fix = agentTaskFix(fmt.Sprintf("Configure a non-empty default base branch in the registration for repository %q, then fetch that branch from origin and re-run boss init check.", f.RepoID))
		return r
	}
	if fact.ReadError != "" {
		r.Status = StatusBlocked
		r.Evidence = fact.ReadError
		r.Recommendation = "Make the base branch available locally to check its harness declaration."
		r.Fix = commandFix("git fetch origin " + shellQuotePath(f.Tracker.BaseBranch))
		return r
	}
	declared, err := MCPDeclared(h.File, fact.BaseData, f.Tracker.MCPServer)
	r.Evidence = fmt.Sprintf("tracker MCP server %q in %s on %s", f.Tracker.MCPServer, h.File, ref)
	if declared && fact.BaseFound {
		r.Status = StatusOK
		if h.Runner == "codex" && !f.Repo.IsTrusted {
			r.Status = StatusRecommended
			r.Evidence += "; Codex ignores an untrusted repository's .codex/config.toml"
			r.Recommendation = "Trust this repository to let Codex use its project MCP configuration."
			r.Fix = commandFix("boss repo update " + shellQuotePath(f.RepoID) + " --trusted")
		}
		return r
	}
	r.Status = StatusRecommended
	if slices.Contains(f.AgentRunners, h.Runner) {
		r.Status = StatusMissing
	}
	r.Evidence += " is not declared"
	if err != nil && fact.BaseFound {
		r.Evidence += "; parse error: " + err.Error()
	}
	declaration := "under mcpServers"
	if h.Runner == "codex" {
		declaration = fmt.Sprintf("under [mcp_servers.%q]", f.Tracker.MCPServer)
	}
	task := fmt.Sprintf("Add tracker MCP server %q %s in %s, using an environment-variable reference for authentication, then commit %s and merge it to %s.", f.Tracker.MCPServer, declaration, h.File, h.File, f.Tracker.BaseBranch)
	if fact.WorkingDeclared {
		r.Evidence += "; the working tree declares it, but the base branch does not"
		task = fmt.Sprintf("Commit %s and merge it to %s so cron sessions can read tracker MCP server %q.", h.File, f.Tracker.BaseBranch, f.Tracker.MCPServer)
	}
	r.Recommendation = "Cron sessions need the tracker MCP declaration on the base branch."
	r.Fix = agentTaskFix(task)
	return r
}
