package setupcheck

import (
	"strings"
	"testing"
)

func TestTrackerMCP_BossInit_AC274901_AC274903_AC274904(t *testing.T) {
	for _, h := range Harnesses {
		t.Run(h.Suffix, func(t *testing.T) {
			for _, tt := range []struct {
				name     string
				change   func(*Facts)
				status   Status
				fixKind  FixKind
				evidence string
			}{
				{"declared", func(f *Facts) {
					v := f.Tracker.Harnesses[h.Suffix]
					v.BaseFound = true
					v.BaseData = trackerDeclaration(h.File)
					f.Tracker.Harnesses[h.Suffix] = v
				}, StatusOK, 0, "origin/main"},
				{"loaded", func(f *Facts) { f.AgentRunners = []string{h.Runner} }, StatusMissing, FixKindAgentTask, h.File},
				{"not loaded", func(*Facts) {}, StatusRecommended, FixKindAgentTask, h.File},
				{"unregistered", func(f *Facts) { f.RepoRegistered = false }, StatusBlocked, FixKindCommand, "not registered"},
				{"resolver error", func(f *Facts) { f.Repo.ResolverError = "resolver unavailable" }, StatusBlocked, FixKindAgentTask, "resolver unavailable"},
				{"github", func(f *Facts) { f.Repo.Tracker = "github" }, StatusOK, 0, "gh"},
				{"no server", func(f *Facts) { f.Tracker.MCPServer = "" }, StatusBlocked, FixKindCommand, "no tracker MCP server"},
				{"no base", func(f *Facts) { f.Tracker.BaseBranch = "" }, StatusBlocked, FixKindAgentTask, "base branch"},
				{"git failure", func(f *Facts) {
					v := f.Tracker.Harnesses[h.Suffix]
					v.ReadError = "git unavailable"
					f.Tracker.Harnesses[h.Suffix] = v
				}, StatusBlocked, FixKindCommand, "git unavailable"},
				{"working only", func(f *Facts) {
					v := f.Tracker.Harnesses[h.Suffix]
					v.WorkingDeclared = true
					f.Tracker.Harnesses[h.Suffix] = v
				}, StatusRecommended, FixKindAgentTask, "working tree"},
			} {
				t.Run(tt.name, func(t *testing.T) {
					f := Facts{RepoRegistered: true, RepoID: "repo-1", Repo: RepoFacts{Tracker: "linear", IsTrusted: true}, Tracker: TrackerFacts{MCPServer: "linear", BaseBranch: "main", Harnesses: map[string]HarnessFact{h.Suffix: {}}}}
					tt.change(&f)
					r := trackerResult(t, f, "tracker-mcp-"+h.Suffix)
					if r.Status != tt.status || !strings.Contains(r.Evidence, tt.evidence) {
						t.Fatalf("got %+v want status=%v evidence=%q", r, tt.status, tt.evidence)
					}
					if tt.fixKind != 0 && (r.Fix == nil || r.Fix.Kind != tt.fixKind) {
						t.Fatalf("fix=%+v", r.Fix)
					}
					if tt.name == "no base" && (!strings.Contains(r.Fix.AgentTask, f.RepoID) || !strings.Contains(r.Fix.AgentTask, "default base branch")) {
						t.Fatalf("missing registration repair task: %+v", r.Fix)
					}
					if tt.fixKind == FixKindAgentTask && tt.status != StatusBlocked {
						for _, s := range []string{h.File, "linear", "main"} {
							if !strings.Contains(r.Fix.AgentTask, s) {
								t.Errorf("fix missing %q: %+v", s, r.Fix)
							}
						}
					}
				})
			}
		})
	}
	f := Facts{RepoRegistered: true, RepoID: "repo-1", Repo: RepoFacts{Tracker: "linear"}, Tracker: TrackerFacts{MCPServer: "linear", BaseBranch: "main", Harnesses: map[string]HarnessFact{"codex": {BaseFound: true, BaseData: trackerDeclaration(".codex/config.toml")}}}}
	r := trackerResult(t, f, "tracker-mcp-codex")
	if r.Status != StatusRecommended || !strings.Contains(r.Fix.Command, "--trusted") {
		t.Fatalf("untrusted=%+v", r)
	}
}

func trackerDeclaration(file string) []byte {
	if file == ".mcp.json" {
		return []byte(`{"mcpServers":{"Linear":{}}}`)
	}
	return []byte("[mcp_servers.\"linear\"]\n")
}
func trackerResult(t *testing.T, f Facts, id string) Result {
	t.Helper()
	for _, r := range Evaluate(f) {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("missing check %s", id)
	return Result{}
}

func TestMCPDeclared_BossInit_AC274902(t *testing.T) {
	for _, tt := range []struct {
		file, data, server string
		want, parseError   bool
	}{
		{".mcp.json", `{"mcpServers":{"Linear":{}}}`, "linear", true, false},
		{".mcp.json", `{"mcpServers":{" Acme_Linear ":{}}}`, "acme-linear", true, false},
		{".mcp.json", `{"mcpServers":{"different":{}}}`, "linear", false, false},
		{".mcp.json", `{`, "linear", false, true},
		{".mcp.json", `{"mcpServers":[]}`, "linear", false, true},
		{".codex/config.toml", "[mcp_servers.linear]\nurl=\"x\"", "linear", true, false},
		{".codex/config.toml", `[mcp_servers."Acme-Linear"]`, "acme_linear", true, false},
		{".codex/config.toml", `[mcp_servers.'ACME_LINEAR']`, "acme-linear", true, false},
		{".codex/config.toml", `[mcp_servers.acme_linear]`, "ACME-LINEAR", true, false},
		{".codex/config.toml", `# [mcp_servers.linear]`, "linear", false, false},
		{".codex/config.toml", `[mcp_servers.other]`, "linear", false, false},
	} {
		t.Run(tt.file+tt.data, func(t *testing.T) {
			got, err := MCPDeclared(tt.file, []byte(tt.data), tt.server)
			if got != tt.want || (err != nil) != tt.parseError {
				t.Fatalf("got %v,%v want %v parseError=%v", got, err, tt.want, tt.parseError)
			}
		})
	}
}

func TestEmptyMCPFileReportsParseError(t *testing.T) {
	f := Facts{RepoRegistered: true, Repo: RepoFacts{Tracker: "linear", IsTrusted: true}, Tracker: TrackerFacts{MCPServer: "linear", BaseBranch: "main", Harnesses: map[string]HarnessFact{"claude-code": {BaseFound: true, BaseData: []byte{}}}}}
	r := trackerResult(t, f, "tracker-mcp-claude-code")
	if r.Status != StatusRecommended || !strings.Contains(r.Evidence, "parse error") {
		t.Fatalf("empty file: %+v", r)
	}
}
