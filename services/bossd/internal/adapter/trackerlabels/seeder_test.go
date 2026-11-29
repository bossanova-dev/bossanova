package trackerlabels

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/recurser/bossalib/contract/plugin/skillpayload"
	"github.com/recurser/bossalib/kit/ghlabel"
	"github.com/recurser/bossd/internal/adapter/verifybridge"
)

func writeFakeToolbox(t *testing.T, skillsRoot string, files ...string) {
	t.Helper()
	for _, rel := range files {
		p := filepath.Join(skillsRoot, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("// stub\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func writeFullFakeToolbox(t *testing.T, skillsRoot string) {
	t.Helper()
	writeFakeToolbox(t, skillsRoot,
		verifybridge.ScriptRelPath,
		filepath.Join("boss-verify", "toolbox", "skill-config.mjs"),
		filepath.Join("boss-verify", "toolbox", "tracker", "github-config.mjs"),
	)
}

func envWithSkillsHome(skillsRoot string) func(string) string {
	return func(k string) string {
		if k == "BOSS_SKILLS_HOME" {
			return skillsRoot
		}
		return ""
	}
}

func emptyHome() string { return "" }

func encodeLabelsJSON(t *testing.T, names []string) []byte {
	t.Helper()
	type item struct {
		Name string `json:"name"`
	}
	items := make([]item, 0, len(names))
	for _, name := range names {
		items = append(items, item{Name: name})
	}
	b, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSeedGitHubCreatesMissingLabelsIdempotently(t *testing.T) {
	skillsRoot := t.TempDir()
	writeFullFakeToolbox(t, skillsRoot)

	existing := []string{"agent-build"}
	var createdCalls []string

	s := &Seeder{
		getenv: envWithSkillsHome(skillsRoot),
		home:   emptyHome,
		runNode: func(_ context.Context, _, _, _ string) ([]byte, error) {
			return []byte(`{"tracker":"github","repository":"o/r","required":["agent-build","boss:todo","boss:priority-1"]}`), nil
		},
		gh: ghlabel.Client{
			Run: func(_ context.Context, args ...string) ([]byte, error) {
				if len(args) >= 2 && args[0] == "label" && args[1] == "list" {
					return encodeLabelsJSON(t, existing), nil
				}
				if len(args) >= 3 && args[0] == "label" && args[1] == "create" {
					createdCalls = append(createdCalls, args[2])
					existing = append(existing, args[2])
					return nil, nil
				}
				t.Fatalf("unexpected gh args: %v", args)
				return nil, nil
			},
		},
	}

	first := s.Seed(context.Background(), "/tmp/repo")
	if first.Gap != "" {
		t.Fatalf("first.Gap = %q, want empty", first.Gap)
	}
	if first.Tracker != "github" || first.Repository != "o/r" {
		t.Fatalf("first = %+v, want tracker=github repo=o/r", first)
	}
	wantCreated := []string{"boss:todo", "boss:priority-1"}
	if !slices.Equal(first.Created, wantCreated) {
		t.Fatalf("first.Created = %v, want %v", first.Created, wantCreated)
	}
	if len(first.Missing) != 0 {
		t.Fatalf("first.Missing = %v, want empty", first.Missing)
	}
	if !slices.Equal(createdCalls, wantCreated) {
		t.Fatalf("createdCalls = %v, want %v (existing label must not be re-created)", createdCalls, wantCreated)
	}

	createdCalls = nil
	second := s.Seed(context.Background(), "/tmp/repo")
	if second.Gap != "" {
		t.Fatalf("second.Gap = %q, want empty", second.Gap)
	}
	if len(second.Created) != 0 {
		t.Fatalf("second.Created = %v, want empty", second.Created)
	}
	if len(second.Missing) != 0 {
		t.Fatalf("second.Missing = %v, want empty", second.Missing)
	}
	if len(createdCalls) != 0 {
		t.Fatalf("second seed created labels %v, want none", createdCalls)
	}
}

func TestSeedGitHubListAndPartialCreateFailures(t *testing.T) {
	skillsRoot := t.TempDir()
	writeFullFakeToolbox(t, skillsRoot)

	t.Run("gh list failure returns all required labels as missing with gap", func(t *testing.T) {
		s := &Seeder{
			getenv: envWithSkillsHome(skillsRoot),
			home:   emptyHome,
			runNode: func(_ context.Context, _, _, _ string) ([]byte, error) {
				return []byte(`{"tracker":"github","repository":"o/r","required":["agent-build","boss:todo"]}`), nil
			},
			gh: ghlabel.Client{
				Run: func(_ context.Context, args ...string) ([]byte, error) {
					return nil, errors.New("gh auth failed")
				},
			},
		}

		got := s.Seed(context.Background(), "/tmp/repo")
		if got.Gap == "" {
			t.Fatal("expected non-empty Gap on gh list failure")
		}
		if got.Tracker != "github" || got.Repository != "o/r" {
			t.Fatalf("got = %+v, want tracker=github repo=o/r", got)
		}
		if len(got.Created) != 0 {
			t.Fatalf("Created = %v, want empty", got.Created)
		}
		wantMissing := []string{"agent-build", "boss:todo"}
		if !slices.Equal(got.Missing, wantMissing) {
			t.Fatalf("Missing = %v, want %v", got.Missing, wantMissing)
		}
	})

	t.Run("gh partial create failure returns created so far, remaining missing, and gap", func(t *testing.T) {
		existing := []string{}
		s := &Seeder{
			getenv: envWithSkillsHome(skillsRoot),
			home:   emptyHome,
			runNode: func(_ context.Context, _, _, _ string) ([]byte, error) {
				return []byte(`{"tracker":"github","repository":"o/r","required":["agent-build","boss:todo","boss:priority-1"]}`), nil
			},
			gh: ghlabel.Client{
				Run: func(_ context.Context, args ...string) ([]byte, error) {
					if len(args) >= 2 && args[0] == "label" && args[1] == "list" {
						return encodeLabelsJSON(t, existing), nil
					}
					if len(args) >= 3 && args[0] == "label" && args[1] == "create" {
						if args[2] == "agent-build" {
							existing = append(existing, args[2])
							return nil, nil
						}
						return nil, errors.New("403 forbidden")
					}
					t.Fatalf("unexpected gh args: %v", args)
					return nil, nil
				},
			},
		}

		got := s.Seed(context.Background(), "/tmp/repo")
		if got.Gap == "" {
			t.Fatal("expected non-empty Gap on partial create failure")
		}
		if !slices.Equal(got.Created, []string{"agent-build"}) {
			t.Fatalf("Created = %v, want [agent-build]", got.Created)
		}
		wantMissing := []string{"boss:todo", "boss:priority-1"}
		if !slices.Equal(got.Missing, wantMissing) {
			t.Fatalf("Missing = %v, want %v", got.Missing, wantMissing)
		}
	})
}

func TestSeedLinearMakesNoGHCall(t *testing.T) {
	skillsRoot := t.TempDir()
	writeFullFakeToolbox(t, skillsRoot)

	s := &Seeder{
		getenv: envWithSkillsHome(skillsRoot),
		home:   emptyHome,
		runNode: func(_ context.Context, _, _, _ string) ([]byte, error) {
			return []byte(`{"tracker":"linear"}`), nil
		},
		gh: ghlabel.Client{
			Run: func(_ context.Context, args ...string) ([]byte, error) {
				t.Fatalf("gh must not be called for Linear tracker, got args: %v", args)
				return nil, nil
			},
		},
	}

	got := s.Seed(context.Background(), "/tmp/repo")
	if got.Tracker != "linear" || got.Repository != "" || got.Gap != "" || len(got.Created) != 0 || len(got.Missing) != 0 {
		t.Fatalf("got = %+v, want {Tracker:linear} only", got)
	}
}

func TestSeedEmptyGitHubRepositoryReportsGap(t *testing.T) {
	skillsRoot := t.TempDir()
	writeFullFakeToolbox(t, skillsRoot)

	s := &Seeder{
		getenv: envWithSkillsHome(skillsRoot),
		home:   emptyHome,
		runNode: func(_ context.Context, _, _, _ string) ([]byte, error) {
			return []byte(`{"tracker":"github","repository":"","required":["agent-build"]}`), nil
		},
		gh: ghlabel.Client{
			Run: func(_ context.Context, args ...string) ([]byte, error) {
				t.Fatalf("gh must not be called when repository is empty, got args: %v", args)
				return nil, nil
			},
		},
	}

	got := s.Seed(context.Background(), "/tmp/repo")
	if got.Tracker != "github" {
		t.Fatalf("Tracker = %q, want github", got.Tracker)
	}
	if got.Gap != "no GitHub repository configured" {
		t.Fatalf("Gap = %q, want %q", got.Gap, "no GitHub repository configured")
	}
}

func TestSeedMissingToolboxReportsInstallGap(t *testing.T) {
	const installHint = "boss skills are not installed; run boss skills install"

	t.Run("verifybridge Locate fails", func(t *testing.T) {
		s := &Seeder{
			getenv: func(string) string { return "" },
			home:   emptyHome,
			runNode: func(_ context.Context, _, _, _ string) ([]byte, error) {
				t.Fatal("node must not run when toolbox is missing")
				return nil, nil
			},
		}
		got := s.Seed(context.Background(), "/tmp/repo")
		if !strings.Contains(got.Gap, installHint) {
			t.Fatalf("Gap = %q, want substring %q", got.Gap, installHint)
		}
		if !strings.Contains(got.Gap, verifybridge.ErrToolboxMissing.Error()) {
			t.Fatalf("Gap = %q, want Locate error %q included", got.Gap, verifybridge.ErrToolboxMissing.Error())
		}
	})

	t.Run("missing skill-config.mjs", func(t *testing.T) {
		skillsRoot := t.TempDir()
		writeFakeToolbox(t, skillsRoot,
			verifybridge.ScriptRelPath,
			filepath.Join("boss-verify", "toolbox", "tracker", "github-config.mjs"),
		)
		s := &Seeder{
			getenv: envWithSkillsHome(skillsRoot),
			home:   emptyHome,
			runNode: func(_ context.Context, _, _, _ string) ([]byte, error) {
				t.Fatal("node must not run when skill-config.mjs is missing")
				return nil, nil
			},
		}
		got := s.Seed(context.Background(), "/tmp/repo")
		if !strings.Contains(got.Gap, installHint) || !strings.Contains(got.Gap, "skill-config.mjs") {
			t.Fatalf("Gap = %q, want install hint and skill-config.mjs", got.Gap)
		}
	})

	t.Run("missing tracker/github-config.mjs", func(t *testing.T) {
		skillsRoot := t.TempDir()
		writeFakeToolbox(t, skillsRoot,
			verifybridge.ScriptRelPath,
			filepath.Join("boss-verify", "toolbox", "skill-config.mjs"),
		)
		s := &Seeder{
			getenv: envWithSkillsHome(skillsRoot),
			home:   emptyHome,
			runNode: func(_ context.Context, _, _, _ string) ([]byte, error) {
				t.Fatal("node must not run when tracker/github-config.mjs is missing")
				return nil, nil
			},
		}
		got := s.Seed(context.Background(), "/tmp/repo")
		if !strings.Contains(got.Gap, installHint) || !strings.Contains(got.Gap, "github-config.mjs") {
			t.Fatalf("Gap = %q, want install hint and github-config.mjs", got.Gap)
		}
	})
}

func TestSeedNodeFailuresAndMalformedOutputReportGap(t *testing.T) {
	skillsRoot := t.TempDir()
	writeFullFakeToolbox(t, skillsRoot)

	cases := []struct {
		name    string
		out     []byte
		nodeErr error
	}{
		{"node error", nil, errors.New("node exited 1: syntax error")},
		{"empty output", []byte("  \n"), nil},
		{"not json", []byte("not json"), nil},
		{"json array", []byte(`[]`), nil},
		{"unknown field", []byte(`{"tracker":"github","repository":"o/r","extra":true}`), nil},
		{"trailing data", []byte(`{"tracker":"linear"} trailing`), nil},
		{"missing tracker", []byte(`{}`), nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Seeder{
				getenv: envWithSkillsHome(skillsRoot),
				home:   emptyHome,
				runNode: func(_ context.Context, _, _, _ string) ([]byte, error) {
					return tc.out, tc.nodeErr
				},
				gh: ghlabel.Client{
					Run: func(_ context.Context, args ...string) ([]byte, error) {
						t.Fatalf("gh must not run on node failure, got args: %v", args)
						return nil, nil
					},
				},
			}
			got := s.Seed(context.Background(), "/tmp/repo")
			if got.Gap == "" {
				t.Fatalf("case %q: expected non-empty Gap", tc.name)
			}
			if tc.nodeErr != nil && !strings.Contains(got.Gap, tc.nodeErr.Error()) {
				t.Fatalf("Gap = %q, want node error %q", got.Gap, tc.nodeErr.Error())
			}
		})
	}
}

func TestSeedLocatesToolboxViaBossSkillsHomeWithEmptyHome(t *testing.T) {
	skillsRoot := t.TempDir()
	writeFullFakeToolbox(t, skillsRoot)

	getenv := envWithSkillsHome(skillsRoot)
	wantGate, err := verifybridge.Locate(getenv, "")
	if err != nil {
		t.Fatalf("verifybridge.Locate: %v", err)
	}
	wantToolboxRoot := filepath.Dir(filepath.Dir(wantGate))

	var gotSkillConfig, gotGitHubConfig string
	s := &Seeder{
		getenv: getenv,
		home:   emptyHome,
		runNode: func(_ context.Context, skillConfigPath, githubConfigPath, _ string) ([]byte, error) {
			gotSkillConfig = skillConfigPath
			gotGitHubConfig = githubConfigPath
			return []byte(`{"tracker":"linear"}`), nil
		},
	}

	got := s.Seed(context.Background(), "/tmp/repo")
	if got.Gap != "" || got.Tracker != "linear" {
		t.Fatalf("Seed = %+v, want clean linear report", got)
	}
	if want := filepath.Join(wantToolboxRoot, "skill-config.mjs"); gotSkillConfig != want {
		t.Fatalf("skillConfigPath = %q, want %q", gotSkillConfig, want)
	}
	if want := filepath.Join(wantToolboxRoot, "tracker", "github-config.mjs"); gotGitHubConfig != want {
		t.Fatalf("githubConfigPath = %q, want %q", gotGitHubConfig, want)
	}
}

func TestSeedExpiredContextCreatesNothingAndReportsDeadline(t *testing.T) {
	skillsRoot := t.TempDir()
	writeFullFakeToolbox(t, skillsRoot)

	ctx, cancel := context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer cancel()

	required := []string{"agent-build", "boss:todo", "boss:priority-1"}
	s := &Seeder{
		getenv: envWithSkillsHome(skillsRoot),
		home:   emptyHome,
		runNode: func(_ context.Context, _, _, _ string) ([]byte, error) {
			return []byte(`{"tracker":"github","repository":"o/r","required":["agent-build","boss:todo","boss:priority-1"]}`), nil
		},
		gh: ghlabel.Client{
			Run: func(_ context.Context, args ...string) ([]byte, error) {
				t.Fatalf("gh must not be invoked with expired context, got args: %v", args)
				return nil, nil
			},
		},
	}

	got := s.Seed(ctx, "/tmp/repo")
	if len(got.Created) != 0 {
		t.Fatalf("Created = %v, want empty", got.Created)
	}
	if !slices.Equal(got.Missing, required) {
		t.Fatalf("Missing = %v, want %v", got.Missing, required)
	}
	if !strings.Contains(got.Gap, context.DeadlineExceeded.Error()) {
		t.Fatalf("Gap = %q, want substring %q", got.Gap, context.DeadlineExceeded.Error())
	}
}

func TestSeedRealNodeWithEmbeddedToolbox(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not available")
	}

	skillsRoot := t.TempDir()
	const payloadPrefix = "skills/boss-verify/toolbox"
	err := fs.WalkDir(skillpayload.SkillsFS, payloadPrefix, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel("skills", path)
		if err != nil {
			return err
		}
		dst := filepath.Join(skillsRoot, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		data, err := fs.ReadFile(skillpayload.SkillsFS, path)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o644)
	})
	if err != nil {
		t.Fatalf("extract boss-verify toolbox from skillpayload: %v", err)
	}

	t.Setenv("LINEAR_API_KEY", "lin_api_should_be_cleared_in_child")

	t.Run("github tracker resolves required labels", func(t *testing.T) {
		repoDir := t.TempDir()
		cfg := `{"adapters":{"tracker":"github"},"trackerConfig":{"github":{"repository":"o/r"}}}`
		if err := os.WriteFile(filepath.Join(repoDir, ".boss-skills.json"), []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}

		var created []string
		s := &Seeder{
			getenv: envWithSkillsHome(skillsRoot),
			home:   emptyHome,
			gh: ghlabel.Client{
				Run: func(_ context.Context, args ...string) ([]byte, error) {
					if len(args) >= 2 && args[0] == "label" && args[1] == "list" {
						return []byte(`[]`), nil
					}
					if len(args) >= 3 && args[0] == "label" && args[1] == "create" {
						created = append(created, args[2])
						return nil, nil
					}
					t.Fatalf("unexpected gh args: %v", args)
					return nil, nil
				},
			},
		}

		got := s.Seed(context.Background(), repoDir)
		if got.Gap != "" {
			t.Fatalf("Gap = %q, want empty", got.Gap)
		}
		if got.Tracker != "github" || got.Repository != "o/r" {
			t.Fatalf("got = %+v, want tracker=github repo=o/r", got)
		}
		if len(got.Missing) != 0 {
			t.Fatalf("Missing = %v, want empty", got.Missing)
		}
		for _, want := range []string{"agent-build", "boss:priority-1", "boss:estimate-8"} {
			if !slices.Contains(got.Created, want) {
				t.Fatalf("Created = %v, want it to contain %q", got.Created, want)
			}
		}
	})

	t.Run("linear tracker omits github fields and skips gh", func(t *testing.T) {
		repoDir := t.TempDir()
		cfg := `{"adapters":{"tracker":"linear"}}`
		if err := os.WriteFile(filepath.Join(repoDir, ".boss-skills.json"), []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}

		s := &Seeder{
			getenv: envWithSkillsHome(skillsRoot),
			home:   emptyHome,
			gh: ghlabel.Client{
				Run: func(_ context.Context, args ...string) ([]byte, error) {
					t.Fatalf("gh must not be called for linear tracker, got args: %v", args)
					return nil, nil
				},
			},
		}

		got := s.Seed(context.Background(), repoDir)
		if got.Gap != "" {
			t.Fatalf("Gap = %q, want empty", got.Gap)
		}
		if got.Tracker != "linear" || got.Repository != "" || len(got.Created) != 0 || len(got.Missing) != 0 {
			t.Fatalf("got = %+v, want {Tracker:linear} with no GitHub fields", got)
		}
	})

	initGitHubOriginRepo := func(t *testing.T, originURL string) string {
		t.Helper()
		if _, err := exec.LookPath("git"); err != nil {
			t.Skip("git not available")
		}
		repoDir := t.TempDir()
		for _, args := range [][]string{
			{"init"},
			{"remote", "add", "origin", originURL},
		} {
			cmd := exec.Command("git", args...)
			cmd.Dir = repoDir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		return repoDir
	}

	t.Run("ambient TRACKER=linear does not override github origin detection", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		t.Setenv("TRACKER", "linear")
		repoDir := initGitHubOriginRepo(t, "https://github.com/acme/app.git")

		s := &Seeder{
			getenv: envWithSkillsHome(skillsRoot),
			home:   emptyHome,
			gh: ghlabel.Client{
				Run: func(_ context.Context, args ...string) ([]byte, error) {
					if len(args) >= 2 && args[0] == "label" && args[1] == "list" {
						return []byte(`[]`), nil
					}
					if len(args) >= 3 && args[0] == "label" && args[1] == "create" {
						return nil, nil
					}
					t.Fatalf("unexpected gh args: %v", args)
					return nil, nil
				},
			},
		}

		got := s.Seed(context.Background(), repoDir)
		if got.Gap != "" {
			t.Fatalf("Gap = %q, want empty", got.Gap)
		}
		if got.Tracker != "github" || got.Repository != "acme/app" {
			t.Fatalf("got = %+v, want tracker=github repo=acme/app", got)
		}
		if !slices.Contains(got.Created, "agent-build") {
			t.Fatalf("Created = %v, want it to contain agent-build", got.Created)
		}
	})

	t.Run("ambient TRACKER=github does not skip Linear MCP detection", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		t.Setenv("TRACKER", "github")
		repoDir := initGitHubOriginRepo(t, "https://github.com/acme/app.git")
		mcpCfg := `{"mcpServers":{"linear":{"url":"https://mcp.linear.app/mcp"}}}`
		if err := os.WriteFile(filepath.Join(repoDir, ".mcp.json"), []byte(mcpCfg), 0o644); err != nil {
			t.Fatal(err)
		}

		s := &Seeder{
			getenv: envWithSkillsHome(skillsRoot),
			home:   emptyHome,
			gh: ghlabel.Client{
				Run: func(_ context.Context, args ...string) ([]byte, error) {
					t.Fatalf("gh must not be called when Linear MCP is configured, got args: %v", args)
					return nil, nil
				},
			},
		}

		got := s.Seed(context.Background(), repoDir)
		if got.Gap != "" {
			t.Fatalf("Gap = %q, want empty", got.Gap)
		}
		if got.Tracker != "linear" || got.Repository != "" || len(got.Created) != 0 || len(got.Missing) != 0 {
			t.Fatalf("got = %+v, want {Tracker:linear} with no GitHub fields", got)
		}
	})
}

func TestLimitedBufferCapsAtLimit(t *testing.T) {
	w := &limitedBuffer{limit: 4}
	if n, err := w.Write([]byte("ab")); err != nil || n != 2 || w.exceeded {
		t.Fatalf("first Write = (%d, %v), exceeded=%v", n, err, w.exceeded)
	}
	if n, err := w.Write([]byte("cd")); err != nil || n != 2 || w.exceeded {
		t.Fatalf("exact-fit Write = (%d, %v), exceeded=%v", n, err, w.exceeded)
	}
	if n, err := w.Write([]byte("e")); err != nil || n != 1 || !w.exceeded {
		t.Fatalf("overflow Write = (%d, %v), exceeded=%v", n, err, w.exceeded)
	}
	if got := w.buf.String(); got != "abcd" {
		t.Fatalf("buf = %q, want %q", got, "abcd")
	}
}

func TestNewReturnsUsableSeeder(t *testing.T) {
	if s := New(); s == nil {
		t.Fatal("New() returned nil")
	}
}
