package skillconfig

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/recurser/bossalib/contract/plugin/skillpayload"
	"github.com/recurser/bossd/internal/domain"
)

func fieldMap(t *testing.T, fields []domain.RepoSetupField) map[string]domain.RepoSetupField {
	t.Helper()
	if len(fields) != len(domain.SkillConfigSetupFieldKeys) && len(fields) != len(domain.SkillConfigSetupFieldKeys)+3 && len(fields) != len(domain.SkillConfigSetupFieldKeys)+7 {
		t.Fatalf("got %d fields, want %d: %+v", len(fields), len(domain.SkillConfigSetupFieldKeys), fields)
	}
	out := make(map[string]domain.RepoSetupField, len(fields))
	for i, wantKey := range domain.SkillConfigSetupFieldKeys {
		if fields[i].Key != wantKey {
			t.Fatalf("fields[%d].Key = %q, want %q", i, fields[i].Key, wantKey)
		}
		out[wantKey] = fields[i]
	}
	for _, f := range fields[len(domain.SkillConfigSetupFieldKeys):] {
		out[f.Key] = f
	}
	return out
}

func assertAllErrorFields(t *testing.T, fields []domain.RepoSetupField, wantSubstr string) {
	t.Helper()
	byKey := fieldMap(t, fields)
	for _, key := range domain.SkillConfigSetupFieldKeys {
		f := byKey[key]
		if f.Value != "" {
			t.Errorf("field %q Value = %q, want empty on error", key, f.Value)
		}
		if f.Source != "" {
			t.Errorf("field %q Source = %q, want empty on error", key, f.Source)
		}
		if f.ErrorMessage == "" {
			t.Errorf("field %q ErrorMessage is empty, want error", key)
		}
		if wantSubstr != "" && !strings.Contains(f.ErrorMessage, wantSubstr) {
			t.Errorf("field %q ErrorMessage = %q, want substring %q", key, f.ErrorMessage, wantSubstr)
		}
	}
}

func runDirectLoadSkillConfig(t *testing.T, node, dir, home string) map[string]string {
	t.Helper()
	scratch := t.TempDir()
	resolved, err := filepath.EvalSymlinks(scratch)
	if err != nil {
		t.Fatalf("eval symlinks: %v", err)
	}
	closure, err := embeddedSkillConfigClosure()
	if err != nil {
		t.Fatalf("embeddedSkillConfigClosure: %v", err)
	}
	modulePath, err := extractClosure(skillpayload.SkillsFS, skillConfigModulePath, closure, resolved)
	if err != nil {
		t.Fatalf("extractClosure: %v", err)
	}

	script := "import { pathToFileURL } from 'node:url'\n" +
		"const mod = await import(pathToFileURL(" + jsString(modulePath) + ").href)\n" +
		"const cfg = mod.loadSkillConfig({ cwd: " + jsString(dir) + ", home: " + jsString(home) + " })\n" +
		"const tc = mod.trackerConfigFor(cfg)\n" +
		"process.stdout.write(JSON.stringify({\n" +
		"  tracker_readiness: mod.trackerReadiness(cfg),\n" +
		"  tracker: mod.adapterFor(cfg, 'tracker') ?? '',\n" +
		"  tracker_team: typeof tc?.team === 'string' ? tc.team : '',\n" +
		"  command_build: mod.command(cfg, 'build') ?? '',\n" +
		"  command_test: mod.command(cfg, 'test') ?? '',\n" +
		"  command_lint: mod.command(cfg, 'lint') ?? '',\n" +
		"  proof_publisher: mod.adapterFor(cfg, 'publish') ?? '',\n" +
		"}))\n"

	cmd := exec.Command(node, "--input-type=module", "-e", script)
	cmd.Dir = resolved
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = waitDelay
	if err := cmd.Run(); err != nil {
		t.Fatalf("direct node loadSkillConfig: %v (stderr: %s)", err, stderr.String())
	}

	var got map[string]string
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal direct node output %q: %v", stdout.String(), err)
	}
	return got
}

func TestResolveRepoSetupRealNode(t *testing.T) {
	node := requireNode(t)
	home := t.TempDir()
	runner := &Runner{Node: node, Home: home}

	t.Run("go.mod without config detects commands", func(t *testing.T) {
		dir := initGitRepo(t, "")
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/app\n\ngo 1.24\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		fields := runner.ResolveRepoSetup(context.Background(), domain.RepoSetupRequest{Dir: dir})
		got := fieldMap(t, fields)
		for _, f := range fields {
			if f.ErrorMessage != "" {
				t.Errorf("field %q unexpected ErrorMessage: %q", f.Key, f.ErrorMessage)
			}
		}

		want := map[string]domain.RepoSetupField{
			domain.RepoSetupKeyTracker:        {Key: domain.RepoSetupKeyTracker, Value: "linear", Source: domain.RepoSetupSourceDefault},
			domain.RepoSetupKeyTrackerTeam:    {Key: domain.RepoSetupKeyTrackerTeam, Value: "", Source: domain.RepoSetupSourceDefault},
			domain.RepoSetupKeyCommandBuild:   {Key: domain.RepoSetupKeyCommandBuild, Value: "go build ./...", Source: domain.RepoSetupSourceDetected},
			domain.RepoSetupKeyCommandTest:    {Key: domain.RepoSetupKeyCommandTest, Value: "go test ./...", Source: domain.RepoSetupSourceDetected},
			domain.RepoSetupKeyCommandLint:    {Key: domain.RepoSetupKeyCommandLint, Value: "", Source: domain.RepoSetupSourceDefault},
			domain.RepoSetupKeyProofPublisher: {Key: domain.RepoSetupKeyProofPublisher, Value: "proof", Source: domain.RepoSetupSourceDefault},
		}
		for key, wantField := range want {
			if got[key] != wantField {
				t.Errorf("field %q = %+v, want %+v", key, got[key], wantField)
			}
		}
	})

	t.Run("skills config overrides commands.test while build stays detected", func(t *testing.T) {
		dir := initGitRepo(t, "")
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/app\n\ngo 1.24\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cfgJSON := `{"commands":{"test":"go test -race ./..."}}`
		if err := os.WriteFile(filepath.Join(dir, ".boss-skills.json"), []byte(cfgJSON), 0o644); err != nil {
			t.Fatal(err)
		}

		fields := runner.ResolveRepoSetup(context.Background(), domain.RepoSetupRequest{Dir: dir})
		got := fieldMap(t, fields)
		for _, f := range fields {
			if f.ErrorMessage != "" {
				t.Errorf("field %q unexpected ErrorMessage: %q", f.Key, f.ErrorMessage)
			}
		}

		if got[domain.RepoSetupKeyCommandTest] != (domain.RepoSetupField{
			Key:    domain.RepoSetupKeyCommandTest,
			Value:  "go test -race ./...",
			Source: domain.RepoSetupSourceSkillsConfig,
		}) {
			t.Errorf("command_test = %+v", got[domain.RepoSetupKeyCommandTest])
		}
		if got[domain.RepoSetupKeyCommandBuild] != (domain.RepoSetupField{
			Key:    domain.RepoSetupKeyCommandBuild,
			Value:  "go build ./...",
			Source: domain.RepoSetupSourceDetected,
		}) {
			t.Errorf("command_build = %+v", got[domain.RepoSetupKeyCommandBuild])
		}
		if got[domain.RepoSetupKeyCommandLint] != (domain.RepoSetupField{
			Key:    domain.RepoSetupKeyCommandLint,
			Value:  "",
			Source: domain.RepoSetupSourceDefault,
		}) {
			t.Errorf("command_lint = %+v", got[domain.RepoSetupKeyCommandLint])
		}
	})

	t.Run("explicit adapters, team, and commands attribute to skills_config", func(t *testing.T) {
		dir := initGitRepo(t, "")
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/app\n\ngo 1.24\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cfgJSON := `{
  "adapters": { "tracker": "linear", "publish": "r2" },
  "trackerConfig": { "linear": { "team": "Platform" } },
  "commands": { "test": "make test-fast", "lint": "make lint" }
}`
		if err := os.WriteFile(filepath.Join(dir, ".boss-skills.json"), []byte(cfgJSON), 0o644); err != nil {
			t.Fatal(err)
		}

		fields := runner.ResolveRepoSetup(context.Background(), domain.RepoSetupRequest{Dir: dir})
		got := fieldMap(t, fields)

		want := map[string]domain.RepoSetupField{
			domain.RepoSetupKeyTracker:        {Key: domain.RepoSetupKeyTracker, Value: "linear", Source: domain.RepoSetupSourceSkillsConfig},
			domain.RepoSetupKeyTrackerTeam:    {Key: domain.RepoSetupKeyTrackerTeam, Value: "Platform", Source: domain.RepoSetupSourceSkillsConfig},
			domain.RepoSetupKeyCommandBuild:   {Key: domain.RepoSetupKeyCommandBuild, Value: "go build ./...", Source: domain.RepoSetupSourceDetected},
			domain.RepoSetupKeyCommandTest:    {Key: domain.RepoSetupKeyCommandTest, Value: "make test-fast", Source: domain.RepoSetupSourceSkillsConfig},
			domain.RepoSetupKeyCommandLint:    {Key: domain.RepoSetupKeyCommandLint, Value: "make lint", Source: domain.RepoSetupSourceSkillsConfig},
			domain.RepoSetupKeyProofPublisher: {Key: domain.RepoSetupKeyProofPublisher, Value: "r2", Source: domain.RepoSetupSourceSkillsConfig},
		}
		for key, wantField := range want {
			if got[key] != wantField {
				t.Errorf("field %q = %+v, want %+v", key, got[key], wantField)
			}
		}
	})

	t.Run("tracker honors repo env overlay (LINEAR_API_KEY, TRACKER, HOME)", func(t *testing.T) {
		dir := initGitRepo(t, "https://github.com/acme/demo.git")

		githubOnly := fieldMap(t, runner.ResolveRepoSetup(context.Background(), domain.RepoSetupRequest{Dir: dir}))
		if githubOnly[domain.RepoSetupKeyTracker] != (domain.RepoSetupField{
			Key:    domain.RepoSetupKeyTracker,
			Value:  "github",
			Source: domain.RepoSetupSourceDetected,
		}) {
			t.Fatalf("github-origin without overlay: tracker = %+v, want github (detected)", githubOnly[domain.RepoSetupKeyTracker])
		}

		withLinearKey := fieldMap(t, runner.ResolveRepoSetup(context.Background(), domain.RepoSetupRequest{
			Dir:          dir,
			HasLinearKey: true,
		}))
		if withLinearKey[domain.RepoSetupKeyTracker] != (domain.RepoSetupField{
			Key:    domain.RepoSetupKeyTracker,
			Value:  "linear",
			Source: domain.RepoSetupSourceDetected,
		}) {
			t.Fatalf("github-origin with HasLinearKey: tracker = %+v, want linear (detected)", withLinearKey[domain.RepoSetupKeyTracker])
		}

		withGithubOverride := fieldMap(t, runner.ResolveRepoSetup(context.Background(), domain.RepoSetupRequest{
			Dir:             dir,
			HasLinearKey:    true,
			TrackerOverride: "github",
		}))
		if withGithubOverride[domain.RepoSetupKeyTracker] != (domain.RepoSetupField{
			Key:    domain.RepoSetupKeyTracker,
			Value:  "github",
			Source: domain.RepoSetupSourceDetected,
		}) {
			t.Fatalf("github-origin with TRACKER=github override: tracker = %+v, want github (detected)", withGithubOverride[domain.RepoSetupKeyTracker])
		}

		withLinearOverride := fieldMap(t, runner.ResolveRepoSetup(context.Background(), domain.RepoSetupRequest{
			Dir:             dir,
			TrackerOverride: "linear",
		}))
		if withLinearOverride[domain.RepoSetupKeyTracker] != (domain.RepoSetupField{
			Key:    domain.RepoSetupKeyTracker,
			Value:  "linear",
			Source: domain.RepoSetupSourceDetected,
		}) {
			t.Fatalf("github-origin with TRACKER=linear override: tracker = %+v, want linear (detected)", withLinearOverride[domain.RepoSetupKeyTracker])
		}

		mcpHome := t.TempDir()
		claudeJSON := `{"mcpServers":{"linear":{"type":"http","url":"https://mcp.linear.app/mcp"}}}`
		if err := os.WriteFile(filepath.Join(mcpHome, ".claude.json"), []byte(claudeJSON), 0o644); err != nil {
			t.Fatal(err)
		}
		withMCPHome := fieldMap(t, runner.ResolveRepoSetup(context.Background(), domain.RepoSetupRequest{
			Dir:  dir,
			Home: mcpHome,
		}))
		if withMCPHome[domain.RepoSetupKeyTracker] != (domain.RepoSetupField{
			Key:    domain.RepoSetupKeyTracker,
			Value:  "linear",
			Source: domain.RepoSetupSourceDetected,
		}) {
			t.Fatalf("github-origin with HOME Linear MCP: tracker = %+v, want linear (detected)", withMCPHome[domain.RepoSetupKeyTracker])
		}
	})

	t.Run("sole trackerConfig block attributes tracker to skills_config", func(t *testing.T) {
		dir := initGitRepo(t, "")
		cfgJSON := `{"trackerConfig":{"github":{"repository":"acme/demo"}}}`
		if err := os.WriteFile(filepath.Join(dir, ".boss-skills.json"), []byte(cfgJSON), 0o644); err != nil {
			t.Fatal(err)
		}

		got := fieldMap(t, runner.ResolveRepoSetup(context.Background(), domain.RepoSetupRequest{Dir: dir}))
		if got[domain.RepoSetupKeyTracker] != (domain.RepoSetupField{
			Key:    domain.RepoSetupKeyTracker,
			Value:  "github",
			Source: domain.RepoSetupSourceSkillsConfig,
		}) {
			t.Fatalf("declared-block tracker = %+v, want github (skills_config)", got[domain.RepoSetupKeyTracker])
		}
	})
}

func TestResolveRepoSetupParityWithDirectLoadSkillConfig(t *testing.T) {
	node := requireNode(t)
	home := t.TempDir()
	runner := &Runner{Node: node, Home: home}

	fixtures := []struct {
		name  string
		files map[string]string
	}{
		{
			name: "go module defaults only",
			files: map[string]string{
				"go.mod": "module example.com/parity\n\ngo 1.24\n",
			},
		},
		{
			name: "go module with skills config override",
			files: map[string]string{
				"go.mod":            "module example.com/parity\n\ngo 1.24\n",
				".boss-skills.json": `{"adapters":{"tracker":"linear","publish":"r2"},"trackerConfig":{"linear":{"team":"Core"}},"commands":{"test":"make test-unit","lint":"make lint"}}`,
			},
		},
		{
			name: "makefile detected targets",
			files: map[string]string{
				"Makefile": "build:\n\t@true\ntest:\n\t@true\ncheck:\n\t@true\n",
			},
		},
	}

	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			dir := initGitRepo(t, "")
			for name, body := range fx.files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			got := fieldMap(t, runner.ResolveRepoSetup(context.Background(), domain.RepoSetupRequest{Dir: dir}))
			direct := runDirectLoadSkillConfig(t, node, dir, home)

			for _, key := range domain.SkillConfigSetupFieldKeys {
				if got[key].ErrorMessage != "" {
					t.Fatalf("field %q unexpected error: %s", key, got[key].ErrorMessage)
				}
				if got[key].Value != direct[key] {
					t.Errorf("parity mismatch for %q: adapter=%q, direct loadSkillConfig=%q", key, got[key].Value, direct[key])
				}
			}
		})
	}
}

func TestResolveRepoSetupFailureModes(t *testing.T) {
	dir := t.TempDir()

	t.Run("nonexistent explicit node path fails open per field", func(t *testing.T) {
		r := &Runner{Node: "/nonexistent/node", Home: t.TempDir()}
		fields := r.ResolveRepoSetup(context.Background(), domain.RepoSetupRequest{Dir: dir})
		assertAllErrorFields(t, fields, ErrNodeMissing.Error())
	})

	t.Run("nil runner fails open without panic", func(t *testing.T) {
		var r *Runner
		fields := r.ResolveRepoSetup(context.Background(), domain.RepoSetupRequest{Dir: dir})
		assertAllErrorFields(t, fields, "not configured")
	})

	t.Run("unreadable checkout dir does not run node", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("shell-script stub node is POSIX-only")
		}
		tmp := t.TempDir()
		marker := filepath.Join(tmp, "ran")
		node := filepath.Join(tmp, "node")
		script := "#!/bin/sh\necho ran > '" + marker + "'\n"
		if err := os.WriteFile(node, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		r := &Runner{Node: node, Home: t.TempDir()}
		fields := r.ResolveRepoSetup(context.Background(), domain.RepoSetupRequest{Dir: filepath.Join(tmp, "missing")})
		assertAllErrorFields(t, fields, "repository has no readable checkout")
		if _, err := os.Stat(marker); err == nil {
			t.Fatal("node ran for missing checkout directory")
		}
	})

	t.Run("cancelled context fails open per field", func(t *testing.T) {
		node := writeStubNode(t, `{}`, "", 0)
		r := &Runner{Node: node, Home: t.TempDir()}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		fields := r.ResolveRepoSetup(ctx, domain.RepoSetupRequest{Dir: dir})
		assertAllErrorFields(t, fields, ErrNodeTimeout.Error())
	})

	cases := []struct {
		name   string
		stdout string
		stderr string
		code   int
		want   string
	}{
		{
			name:   "non-zero exit",
			stderr: "boom from node",
			code:   1,
			want:   ErrNodeExit.Error(),
		},
		{
			name:   "empty stdout exit 0",
			stdout: "",
			code:   0,
			want:   ErrEmptyOutput.Error(),
		},
		{
			name:   "bad JSON",
			stdout: "not-json",
			code:   0,
			want:   ErrBadJSON.Error(),
		},
		{
			name:   "trailing output after JSON",
			stdout: `{"tracker":{"value":"linear","source":"default"},"tracker_team":{"value":"","source":"default"},"command_build":{"value":"","source":"default"},"command_test":{"value":"","source":"default"},"command_lint":{"value":"","source":"default"},"proof_publisher":{"value":"proof","source":"default"}} extra`,
			code:   0,
			want:   ErrBadJSON.Error(),
		},
		{
			name:   "missing required field",
			stdout: `{"tracker":{"value":"linear","source":"default"}}`,
			code:   0,
			want:   ErrShape.Error(),
		},
		{
			name:   "unknown source value",
			stdout: `{"tracker":{"value":"linear","source":"bogus"},"tracker_team":{"value":"","source":"default"},"command_build":{"value":"","source":"default"},"command_test":{"value":"","source":"default"},"command_lint":{"value":"","source":"default"},"proof_publisher":{"value":"proof","source":"default"},"tracker_readiness":{"value":"ready","source":"default"},"merge_policy":{"value":"default","source":"default"}}`,
			code:   0,
			want:   "unknown source",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			node := writeStubNode(t, tc.stdout, tc.stderr, tc.code)
			r := &Runner{Node: node, Home: t.TempDir()}
			fields := r.ResolveRepoSetup(context.Background(), domain.RepoSetupRequest{Dir: dir})
			assertAllErrorFields(t, fields, tc.want)
		})
	}
}
