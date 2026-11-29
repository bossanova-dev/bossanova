package skills

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	libskillinstall "github.com/recurser/bossalib/contract/plugin/skillinstall"
)

const (
	antigravityPlanGate  = `node "$HOME/.gemini/config/skills/boss-plan/toolbox/cron-gates/boss-plan.mjs"`
	antigravityBuildGate = `node "$HOME/.gemini/config/skills/boss-build/toolbox/cron-gates/boss-build.mjs"`
)

func writeAntigravityMCPConfig(t *testing.T, home, body string) {
	t.Helper()
	p := filepath.Join(home, ".gemini", "config", "mcp_config.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func newAntigravityCronFixture(t *testing.T, loaded ...string) *cronFixture {
	t.Helper()
	f := newCronFixture(t, loaded...)
	t.Setenv("HOME", f.home)
	f.env.SkillRoot = defaultCronSkillRoot
	installStubStageGates(t, filepath.Join(f.home, ".gemini", "config", "skills"))
	writeExecutable(t, f.serviceDir, "agy", "exit 0\n")
	writeAntigravityMCPConfig(t, f.home, `{"mcpServers":{"linear":{"serverUrl":"https://mcp.linear.app/mcp"}}}`)
	f.repo.IsTrusted = true
	return f
}

func TestDefaultCronSkillRootAntigravity(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	got, err := defaultCronSkillRoot("antigravity")
	if err != nil {
		t.Fatalf("defaultCronSkillRoot(antigravity): %v", err)
	}
	want, err := libskillinstall.DirForAgent(libskillinstall.AgentAntigravity)
	if err != nil {
		t.Fatalf("DirForAgent(AgentAntigravity): %v", err)
	}
	if got != want {
		t.Fatalf("defaultCronSkillRoot(antigravity) = %q, want %q", got, want)
	}
}

func TestInitCronAntigravityVariant_BossInit_AC261901(t *testing.T) {
	for _, tc := range []struct {
		name  string
		agent string
	}{
		{name: "canonical", agent: "antigravity"},
		{name: "case and whitespace", agent: " Antigravity "},
		{name: "agy alias", agent: "agy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAntigravityCronFixture(t, "claude", "antigravity")
			res, report := f.run(initCronRequest{stages: []string{"plan", "build"}, agent: tc.agent})
			calls := f.daemon.CreateCronJobCalls()
			if len(calls) != 2 {
				t.Fatalf("want 2 creates, got %+v\n%s", calls, report)
			}
			want := []struct {
				name, prompt, gate string
			}{
				{name: "factory-plan", prompt: "/boss-plan", gate: antigravityPlanGate},
				{name: "factory-build", prompt: "/boss-build", gate: antigravityBuildGate},
			}
			for i, w := range want {
				c := calls[i]
				if c.Name != w.name || c.Prompt != w.prompt || c.GateCommand != w.gate || c.AgentName != "antigravity" || !c.IsEnabled {
					t.Fatalf("stage %d: got %+v, want %+v\n%s", i, c, w, report)
				}
			}
			if res.Agent != "antigravity" || len(res.LeftToDo) != 0 {
				t.Fatalf("unexpected result: %+v\n%s", res, report)
			}
		})
	}

	t.Run("unsupported agent lists claude, codex and antigravity", func(t *testing.T) {
		req := initCronRequest{stages: []string{"plan"}, agent: "opencode"}
		err := req.normalize()
		if err == nil {
			t.Fatal("opencode accepted")
		}
		for _, want := range []string{"claude", "codex", "antigravity"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error %q missing %q", err.Error(), want)
			}
		}
	})

	t.Run("resolver resolves antigravity and keeps claude the default", func(t *testing.T) {
		f := newAntigravityCronFixture(t, "claude", "codex", "antigravity")
		r, err := NewFactoryCronResolver(context.Background(), f.c, f.configPath, f.env)
		if err != nil {
			t.Fatal(err)
		}
		got, err := r.Resolve("build", "antigravity")
		if err != nil || got.Agent != "antigravity" || got.Prompt != "/boss-build" || got.GateCommand != antigravityBuildGate || len(got.PreflightFailures) != 0 {
			t.Fatalf("antigravity %+v %v", got, err)
		}
		if def, err := r.Resolve("build", ""); err != nil || def.Agent != "claude" {
			t.Fatalf("default %+v %v", def, err)
		}
		if _, err := r.Resolve("build", "opencode"); err == nil {
			t.Fatal("opencode resolved a pipeline cron")
		}
	})
}

func TestInitCronAgentEligibilityAntigravity_BossInit_AC261902(t *testing.T) {
	t.Run("antigravity is third and requires loaded runner", func(t *testing.T) {
		f := newAntigravityCronFixture(t, "claude", "codex")
		elig, err := initCronAgentEligibility(context.Background(), f.c, f.serviceDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(elig) != 3 || elig[0].Name != "claude" || elig[1].Name != "codex" || elig[2].Name != "antigravity" {
			t.Fatalf("unexpected eligibility order: %+v", elig)
		}
		if elig[2].Eligible() || elig[2].CLIPath == "" {
			t.Fatalf("antigravity should have CLI on PATH but not loaded: %+v", elig[2])
		}
		_, err = setupInitCron(context.Background(), f.c, f.repo, f.repoDir, f.configPath, initCronRequest{stages: []string{"plan"}, agent: "antigravity"}, f.env)
		if err == nil || !strings.Contains(err.Error(), "has not loaded its runner") {
			t.Fatalf("--agent antigravity without runner: %v", err)
		}
		if len(f.daemon.CreateCronJobCalls()) != 0 {
			t.Fatal("created a job for an ineligible agent")
		}
	})

	t.Run("antigravity requires agy on daemon service PATH", func(t *testing.T) {
		f := newAntigravityCronFixture(t, "claude", "codex", "antigravity")
		if err := os.Remove(filepath.Join(f.serviceDir, "agy")); err != nil {
			t.Fatal(err)
		}
		elig, err := initCronAgentEligibility(context.Background(), f.c, f.serviceDir)
		if err != nil {
			t.Fatal(err)
		}
		if elig[2].Eligible() || !elig[2].Loaded || elig[2].CLIPath != "" {
			t.Fatalf("antigravity should be loaded with missing CLI: %+v", elig[2])
		}
		_, err = setupInitCron(context.Background(), f.c, f.repo, f.repoDir, f.configPath, initCronRequest{stages: []string{"plan"}, agent: "antigravity"}, f.env)
		if err == nil || !strings.Contains(err.Error(), "the `agy` CLI is not on the daemon's service PATH") {
			t.Fatalf("--agent antigravity without agy CLI: %v", err)
		}
		if len(f.daemon.CreateCronJobCalls()) != 0 {
			t.Fatal("created a job without agy CLI")
		}
	})

	t.Run("all three eligible defaults to claude", func(t *testing.T) {
		f := newAntigravityCronFixture(t, "claude", "codex", "antigravity")
		res, _ := f.run(initCronRequest{stages: []string{"plan"}})
		if res.Agent != "claude" {
			t.Fatalf("default agent = %q, want claude", res.Agent)
		}
	})

	t.Run("only antigravity eligible picks antigravity", func(t *testing.T) {
		f := newAntigravityCronFixture(t, "antigravity")
		res, _ := f.run(initCronRequest{stages: []string{"plan"}})
		if res.Agent != "antigravity" {
			t.Fatalf("default agent = %q, want antigravity", res.Agent)
		}
	})
}

func TestInitCronAntigravityGlobalMCPDeclaration_BossInit_AC261903(t *testing.T) {
	for _, tc := range []struct {
		name      string
		config    *string
		mcpServer string
		wantTodo  bool
	}{
		{
			name:      "missing mcp_config.json",
			config:    nil,
			mcpServer: "linear",
			wantTodo:  true,
		},
		{
			name:      "malformed JSON",
			config:    stringPtr("{not valid json"),
			mcpServer: "linear",
			wantTodo:  true,
		},
		{
			name:      "valid JSON without server",
			config:    stringPtr(`{"mcpServers":{"other":{"serverUrl":"https://example.test/mcp"}}}`),
			mcpServer: "linear",
			wantTodo:  true,
		},
		{
			name:      "declared with case folding",
			config:    stringPtr(`{"mcpServers":{"Linear":{"serverUrl":"https://mcp.linear.app/mcp"}}}`),
			mcpServer: "linear",
			wantTodo:  false,
		},
		{
			name:      "declared with separator folding",
			config:    stringPtr(`{"mcpServers":{"bossanova_linear":{"serverUrl":"https://mcp.linear.app/mcp"}}}`),
			mcpServer: "bossanova-linear",
			wantTodo:  false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAntigravityCronFixture(t, "antigravity")
			f.repo.IsTrusted = true
			f.baseFiles = map[string][]byte{}
			mcpPath := filepath.Join(f.home, ".gemini", "config", "mcp_config.json")
			if tc.config == nil {
				if err := os.Remove(mcpPath); err != nil {
					t.Fatal(err)
				}
			} else {
				writeAntigravityMCPConfig(t, f.home, *tc.config)
			}
			f.effectiveFn = func(string, string, []byte) (CronEffective, error) {
				eff := defaultCronEffective()
				eff.MCPServer = CronEffectiveString{Value: stringPtr(tc.mcpServer)}
				return eff, nil
			}
			res, report := f.run(initCronRequest{stages: []string{"plan"}, agent: "antigravity"})
			if !tc.wantTodo {
				if len(res.LeftToDo) != 0 {
					t.Fatalf("unexpected left-to-do:\n%s", report)
				}
				return
			}
			if len(res.LeftToDo) != 1 {
				t.Fatalf("want exactly 1 left-to-do, got %d:\n%s", len(res.LeftToDo), report)
			}
			todo := res.LeftToDo[0]
			for _, want := range []string{tc.mcpServer, "~/.gemini/config/mcp_config.json", "agy mcp add"} {
				if !strings.Contains(todo, want) {
					t.Fatalf("left-to-do %q missing %q", todo, want)
				}
			}
			if strings.Contains(todo, ".mcp.json") {
				t.Fatalf("antigravity left-to-do mentioned .mcp.json: %q", todo)
			}
		})
	}
}

func TestInitCronUntrustedAntigravityRepoNeedsTrust_BossInit_AC261904(t *testing.T) {
	const trustCmd = "boss repo update repo-1 --trusted"
	for _, tc := range []struct {
		name      string
		trusted   bool
		mcpServer *string
		wantNote  bool
	}{
		{name: "untrusted with MCP server", trusted: false, mcpServer: stringPtr("linear"), wantNote: true},
		{name: "trusted with MCP server", trusted: true, mcpServer: stringPtr("linear"), wantNote: false},
		{name: "untrusted without MCP server", trusted: false, mcpServer: nil, wantNote: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAntigravityCronFixture(t, "antigravity")
			f.repo.IsTrusted = tc.trusted
			f.effectiveFn = func(string, string, []byte) (CronEffective, error) {
				eff := defaultCronEffective()
				eff.MCPServer = CronEffectiveString{Value: tc.mcpServer}
				return eff, nil
			}
			res, report := f.run(initCronRequest{stages: []string{"plan"}, agent: "antigravity"})
			calls := f.daemon.CreateCronJobCalls()
			if len(calls) != 1 || !calls[0].IsEnabled {
				t.Fatalf("want 1 enabled job, got %+v\n%s", calls, report)
			}
			todo := strings.Join(res.LeftToDo, "\n")
			if got := strings.Contains(todo, trustCmd); got != tc.wantNote {
				t.Fatalf("trust note present = %v, want %v:\n%s", got, tc.wantNote, report)
			}
			if !tc.wantNote && len(res.LeftToDo) != 0 {
				t.Fatalf("unexpected left-to-do:\n%s", report)
			}
		})
	}
}
