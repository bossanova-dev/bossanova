package skills

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"github.com/recurser/boss/internal/accountflow"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"
)

type initShowClientFake struct {
	Client
	t               *testing.T
	repos           []*pb.Repo
	listReposErr    error
	getRepoSetup    func(context.Context, string) (*pb.GetRepoSetupResponse, error)
	getSetupRepoIDs []string
}

func (f *initShowClientFake) ListRepos(context.Context) ([]*pb.Repo, error) {
	if f.listReposErr != nil {
		return nil, f.listReposErr
	}
	return f.repos, nil
}

func (f *initShowClientFake) GetRepoSetup(ctx context.Context, repoID string) (*pb.GetRepoSetupResponse, error) {
	f.getSetupRepoIDs = append(f.getSetupRepoIDs, repoID)
	return f.getRepoSetup(ctx, repoID)
}

func (f *initShowClientFake) RegisterRepo(context.Context, *pb.RegisterRepoRequest) (*pb.Repo, error) {
	f.t.Fatal("boss init --show must not call RegisterRepo")
	return nil, nil
}

func (f *initShowClientFake) UpdateRepo(context.Context, *pb.UpdateRepoRequest) (*pb.Repo, error) {
	f.t.Fatal("boss init --show must not call UpdateRepo")
	return nil, nil
}

func (f *initShowClientFake) CreateCronJob(context.Context, *pb.CreateCronJobRequest) (*pb.CronJob, error) {
	f.t.Fatal("boss init --show must not call CreateCronJob")
	return nil, nil
}

func (f *initShowClientFake) UpdateCronJob(context.Context, *pb.UpdateCronJobRequest) (*pb.CronJob, error) {
	f.t.Fatal("boss init --show must not call UpdateCronJob")
	return nil, nil
}

func sampleRepoSetupResponse() *pb.GetRepoSetupResponse {
	return &pb.GetRepoSetupResponse{
		Fields: []*pb.RepoSetupField{
			{Key: "tracker", Value: "linear", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_SKILLS_CONFIG},
			{Key: "tracker_team", Value: "ENG", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_SKILLS_CONFIG},
			{Key: "command_build", Value: "make build", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_DETECTED},
			{Key: "command_test", Value: "make test", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_SKILLS_CONFIG},
			{Key: "command_lint", Value: "make lint", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_DETECTED},
			{Key: "proof_publisher", Value: "github", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_DEFAULT},
			{Key: "setup_script", Value: "pnpm install", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
			{Key: "serve_script", Value: "", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
			{Key: "stages", Value: "plan,build,verify", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_CRON_JOBS},
			{Key: "merge_strategy", Value: "squash", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
			{Key: "can_auto_merge", Value: "false", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
			{Key: "can_auto_merge_dependabot", Value: "true", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
			{Key: "can_auto_repair", Value: "true", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
			{Key: "is_trusted", Value: "true", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
		},
	}
}

func TestInitShowTextReadOnlyAndNonInteractive_BossInit_AC267901(t *testing.T) {
	dir := initGitRepo(t)
	main, err := MainCheckout(context.Background(), dir)
	if err != nil {
		t.Fatalf("MainCheckout: %v", err)
	}

	skillsPath := filepath.Join(dir, ".boss-skills.json")
	projectPath := filepath.Join(dir, ".boss-project.json")
	origSkills := []byte("{\"commands\":{\"test\":\"make test\"}}\n")
	origProject := []byte("{\"version\":1}\n")
	if err := os.WriteFile(skillsPath, origSkills, 0o644); err != nil {
		t.Fatalf("write .boss-skills.json: %v", err)
	}
	if err := os.WriteFile(projectPath, origProject, 0o644); err != nil {
		t.Fatalf("write .boss-project.json: %v", err)
	}

	resp := sampleRepoSetupResponse()
	fake := &initShowClientFake{
		t:     t,
		repos: []*pb.Repo{{Id: "repo-42", LocalPath: main}},
		getRepoSetup: func(_ context.Context, repoID string) (*pb.GetRepoSetupResponse, error) {
			if repoID != "repo-42" {
				t.Fatalf("GetRepoSetup repoID = %q, want repo-42", repoID)
			}
			return resp, nil
		},
	}

	g := New(func(*cobra.Command) (Client, error) { return fake, nil }, Config{})
	g.InitIsTerminal = func() bool { return true }
	g.initNewPrompter = func(*cobra.Command) accountflow.Prompter {
		t.Fatal("boss init --show must never prompt on a terminal")
		return nil
	}

	out, err := runInitSubtree(t, g, "", "init", "--show", "--dir", dir)
	if err != nil {
		t.Fatalf("boss init --show error = %v", err)
	}
	if len(fake.getSetupRepoIDs) != 1 || fake.getSetupRepoIDs[0] != "repo-42" {
		t.Fatalf("GetRepoSetup calls = %v, want [repo-42]", fake.getSetupRepoIDs)
	}

	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 14 {
		t.Fatalf("got %d lines, want 14:\n%s", len(lines), out)
	}

	wantOrder := []struct {
		key    string
		value  string
		source string
	}{
		{"tracker", "linear", "(skills config)"},
		{"tracker_team", "ENG", "(skills config)"},
		{"command_build", "make build", "(detected)"},
		{"command_test", "make test", "(skills config)"},
		{"command_lint", "make lint", "(detected)"},
		{"proof_publisher", "github", "(default)"},
		{"setup_script", "pnpm install", "(repo settings)"},
		{"serve_script", "", "(repo settings)"},
		{"stages", "plan,build,verify", "(cron jobs)"},
		{"merge_strategy", "squash", "(repo settings)"},
		{"can_auto_merge", "false", "(repo settings)"},
		{"can_auto_merge_dependabot", "true", "(repo settings)"},
		{"can_auto_repair", "true", "(repo settings)"},
		{"is_trusted", "true", "(repo settings)"},
	}

	sourceCol := -1
	for i, want := range wantOrder {
		line := lines[i]
		if !strings.HasPrefix(line, want.key+"  ") {
			t.Errorf("line %d (%q) does not start with %q + two spaces", i, line, want.key)
		}
		if want.value != "" && !strings.Contains(line, want.value) {
			t.Errorf("line %d (%q) missing value %q", i, line, want.value)
		}
		if !strings.HasSuffix(line, want.source) {
			t.Errorf("line %d (%q) does not end with %q", i, line, want.source)
		}
		col := strings.LastIndex(line, "(")
		if sourceCol == -1 {
			sourceCol = col
		} else if col != sourceCol {
			t.Errorf("line %d source column = %d, want aligned column %d:\n%s", i, col, sourceCol, out)
		}
	}

	gotSkills, err := os.ReadFile(skillsPath)
	if err != nil || string(gotSkills) != string(origSkills) {
		t.Fatalf(".boss-skills.json changed: err=%v content=%q", err, gotSkills)
	}
	gotProject, err := os.ReadFile(projectPath)
	if err != nil || string(gotProject) != string(origProject) {
		t.Fatalf(".boss-project.json changed: err=%v content=%q", err, gotProject)
	}
}

func TestInitShowJSONUnregisteredAndFlagConflicts_BossInit_AC267902(t *testing.T) {
	t.Run("json output is valid deterministic protojson matching response", func(t *testing.T) {
		dir := initGitRepo(t)
		main, err := MainCheckout(context.Background(), dir)
		if err != nil {
			t.Fatalf("MainCheckout: %v", err)
		}
		resp := sampleRepoSetupResponse()
		fake := &initShowClientFake{
			t:     t,
			repos: []*pb.Repo{{Id: "repo-json", LocalPath: main}},
			getRepoSetup: func(context.Context, string) (*pb.GetRepoSetupResponse, error) {
				return resp, nil
			},
		}
		g := New(func(*cobra.Command) (Client, error) { return fake, nil }, Config{})
		g.InitIsTerminal = func() bool { return true }

		out1, err := runInitSubtree(t, g, "", "init", "--show", "--json", "--dir", dir)
		if err != nil {
			t.Fatalf("boss init --show --json error = %v", err)
		}
		out2, err := runInitSubtree(t, g, "", "init", "--show", "--json", "--dir", dir)
		if err != nil {
			t.Fatalf("second boss init --show --json error = %v", err)
		}
		if out1 != out2 {
			t.Fatalf("--json output is not deterministic:\nfirst:\n%s\nsecond:\n%s", out1, out2)
		}

		var rawMap map[string]any
		if err := json.Unmarshal([]byte(out1), &rawMap); err != nil {
			t.Fatalf("output is not valid JSON: %v\n%s", err, out1)
		}
		if !strings.Contains(out1, `"REPO_SETUP_SOURCE_SKILLS_CONFIG"`) || !strings.Contains(out1, `"REPO_SETUP_SOURCE_CRON_JOBS"`) {
			t.Fatalf("JSON missing proto enum names:\n%s", out1)
		}

		var decoded pb.GetRepoSetupResponse
		if err := protojson.Unmarshal([]byte(out1), &decoded); err != nil {
			t.Fatalf("protojson.Unmarshal: %v\n%s", err, out1)
		}
		if len(decoded.GetFields()) != len(resp.GetFields()) {
			t.Fatalf("decoded %d fields, want %d", len(decoded.GetFields()), len(resp.GetFields()))
		}
		for i, want := range resp.GetFields() {
			got := decoded.GetFields()[i]
			if got.GetKey() != want.GetKey() || got.GetValue() != want.GetValue() || got.GetSource() != want.GetSource() || got.GetErrorMessage() != want.GetErrorMessage() {
				t.Errorf("field[%d] = %+v, want %+v", i, got, want)
			}
		}
	})

	t.Run("unregistered checkout exits non-zero naming both registration commands", func(t *testing.T) {
		dir := initGitRepo(t)
		fake := &initShowClientFake{
			t:     t,
			repos: nil,
			getRepoSetup: func(context.Context, string) (*pb.GetRepoSetupResponse, error) {
				t.Fatal("GetRepoSetup must not be called for unregistered checkout")
				return nil, nil
			},
		}
		g := New(func(*cobra.Command) (Client, error) { return fake, nil }, Config{})

		out, err := runInitSubtree(t, g, "", "init", "--show", "--dir", dir)
		if err == nil {
			t.Fatalf("expected error for unregistered checkout, got nil (out=%q)", out)
		}
		msg := err.Error()
		if !strings.Contains(msg, "not registered") || !strings.Contains(msg, "boss repo add") || !strings.Contains(msg, "boss init --register") {
			t.Fatalf("unregistered error = %q, want mention of not registered, boss repo add, and boss init --register", msg)
		}
	})

	t.Run("show rejects write and setup flags without touching disk or daemon", func(t *testing.T) {
		dir := initGitRepo(t)
		cases := [][]string{
			{"init", "--show", "--force", "--dir", dir},
			{"init", "--show", "--merge", "--dir", dir},
			{"init", "--show", "--register", "--dir", dir},
			{"init", "--show", "--no-register", "--dir", dir},
			{"init", "--show", "--trusted", "--dir", dir},
			{"init", "--show", "--cron", "plan", "--dir", dir},
			{"init", "--show", "--agent", "claude", "--dir", dir},
			{"init", "--show", "--update-crons", "--dir", dir},
			{"init", "--show", "--yes", "--dir", dir},
			{"init", "--show", "--allow-branch", "--dir", dir},
			{"init", "--show", "--tracker", "linear", "--dir", dir},
			{"init", "--show", "--team", "ENG", "--dir", dir},
			{"init", "--show", "--github-repo", "owner/repo", "--dir", dir},
			{"init", "--show", "--state", "unplanned=Backlog", "--dir", dir},
			{"init", "--show", "--label", "planned=ready", "--dir", dir},
			{"init", "--show", "--create-labels", "--dir", dir},
			{"init", "--show", "--assignee-me", "--dir", dir},
			{"init", "--show", "--linear-key-stdin", "--dir", dir},
			{"init", "--show", "--sentry-token-stdin", "--dir", dir},
			{"init", "--show", "--sentry-org", "my-org", "--dir", dir},
			{"init", "--show", "--store-env-keys", "--dir", dir},
			{"init", "--json", "--dir", dir},
		}

		for _, args := range cases {
			name := strings.Join(args[1:len(args)-2], " ")
			t.Run(name, func(t *testing.T) {
				g := New(func(*cobra.Command) (Client, error) {
					t.Fatal("daemon client must not be constructed on usage error")
					return nil, nil
				}, Config{})
				g.InitIsTerminal = func() bool { return true }

				_, err := runInitSubtree(t, g, "", args...)
				if err == nil {
					t.Fatalf("expected usage error for %v, got nil", args)
				}
				if _, statErr := os.Stat(filepath.Join(dir, ".boss-skills.json")); !os.IsNotExist(statErr) {
					t.Fatalf(".boss-skills.json was written on usage error (%v)", statErr)
				}
			})
		}
	})
}

func TestInitShowSkillConfigErrorDegradesPerField_BossInit_AC267903(t *testing.T) {
	dir := initGitRepo(t)
	main, err := MainCheckout(context.Background(), dir)
	if err != nil {
		t.Fatalf("MainCheckout: %v", err)
	}

	const nodeErr = "node runtime not found on daemon PATH"
	resp := &pb.GetRepoSetupResponse{
		Fields: []*pb.RepoSetupField{
			{Key: "tracker", ErrorMessage: nodeErr},
			{Key: "tracker_team", ErrorMessage: nodeErr},
			{Key: "command_build", ErrorMessage: nodeErr},
			{Key: "command_test", ErrorMessage: nodeErr},
			{Key: "command_lint", ErrorMessage: nodeErr},
			{Key: "proof_publisher", ErrorMessage: nodeErr},
			{Key: "setup_script", Value: "make deps", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
			{Key: "serve_script", Value: "make dev", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
			{Key: "stages", Value: "plan,build", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_CRON_JOBS},
			{Key: "merge_strategy", Value: "rebase", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
			{Key: "can_auto_merge", Value: "true", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
			{Key: "can_auto_merge_dependabot", Value: "false", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
			{Key: "can_auto_repair", Value: "true", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
			{Key: "is_trusted", Value: "false", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
		},
	}

	fake := &initShowClientFake{
		t:     t,
		repos: []*pb.Repo{{Id: "repo-err", LocalPath: main}},
		getRepoSetup: func(context.Context, string) (*pb.GetRepoSetupResponse, error) {
			return resp, nil
		},
	}
	g := New(func(*cobra.Command) (Client, error) { return fake, nil }, Config{})

	out, err := runInitSubtree(t, g, "", "init", "--show", "--dir", dir)
	if err != nil {
		t.Fatalf("boss init --show error = %v", err)
	}

	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 14 {
		t.Fatalf("got %d lines, want 14:\n%s", len(lines), out)
	}

	for i := range 6 {
		line := lines[i]
		if !strings.Contains(line, nodeErr) {
			t.Errorf("skill-config line %d (%q) missing error message %q", i, line, nodeErr)
		}
		if !strings.HasSuffix(line, "(error)") {
			t.Errorf("skill-config line %d (%q) should end with (error), not default/empty", i, line)
		}
		if strings.Contains(line, "(default)") {
			t.Errorf("skill-config line %d (%q) must not show misleading (default)", i, line)
		}
	}

	for _, want := range []string{
		"setup_script",
		"make deps",
		"(repo settings)",
		"stages",
		"plan,build",
		"(cron jobs)",
		"merge_strategy",
		"rebase",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}

	jsonOut, err := runInitSubtree(t, g, "", "init", "--show", "--json", "--dir", dir)
	if err != nil {
		t.Fatalf("boss init --show --json error = %v", err)
	}
	var decoded pb.GetRepoSetupResponse
	if err := protojson.Unmarshal([]byte(jsonOut), &decoded); err != nil {
		t.Fatalf("protojson.Unmarshal: %v\n%s", err, jsonOut)
	}
	if decoded.GetFields()[0].GetErrorMessage() != nodeErr {
		t.Fatalf("decoded[0].error_message = %q, want %q", decoded.GetFields()[0].GetErrorMessage(), nodeErr)
	}
	if decoded.GetFields()[8].GetValue() != "plan,build" {
		t.Fatalf("decoded[8].value = %q, want plan,build", decoded.GetFields()[8].GetValue())
	}
}

func TestInitShowSanitizesTerminalEscapesAndBidiControls(t *testing.T) {
	dir := initGitRepo(t)
	main, err := MainCheckout(context.Background(), dir)
	if err != nil {
		t.Fatalf("MainCheckout: %v", err)
	}

	resp := &pb.GetRepoSetupResponse{
		Fields: []*pb.RepoSetupField{
			{
				Key:    "command_build",
				Value:  "\x1b[31mmake build\x1b[0m\x1b]0;pwned\x07\x1b]8;;https://evil.example\x1b\\ok\x1b]8;;\x1b\\",
				Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_SKILLS_CONFIG,
			},
			{
				Key:    "tracker_team",
				Value:  "Core\u202e\u2066Team\u2069\u2028line2\u2029line3\x07\x08\u009b32m",
				Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_SKILLS_CONFIG,
			},
			{
				Key:          "command_test",
				ErrorMessage: "\x1b[31mparse failed\x1b[0m\n\x1b]52;c;YWJj\x07\u202ebad config",
			},
			{
				Key:          "command_lint",
				ErrorMessage: "\x1b[31m\x1b[0m",
			},
		},
	}

	fake := &initShowClientFake{
		t:     t,
		repos: []*pb.Repo{{Id: "repo-untrusted", LocalPath: main}},
		getRepoSetup: func(context.Context, string) (*pb.GetRepoSetupResponse, error) {
			return resp, nil
		},
	}
	g := New(func(*cobra.Command) (Client, error) { return fake, nil }, Config{})

	out, err := runInitSubtree(t, g, "", "init", "--show", "--dir", dir)
	if err != nil {
		t.Fatalf("boss init --show error = %v", err)
	}

	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("got %d lines, want 4:\n%q", len(lines), out)
	}

	for i, line := range lines {
		for _, r := range line {
			if !unicode.IsPrint(r) {
				t.Errorf("line %d contains non-printable rune %U: %q", i, r, line)
			}
		}
	}
	for _, forbidden := range []string{"\x1b", "pwned", "evil.example", "YWJj", "\u202e", "\u2066", "\u2069", "\u2028", "\u2029", "\x07", "\x08", "\u009b"} {
		if strings.Contains(out, forbidden) {
			t.Errorf("output still contains %q:\n%q", forbidden, out)
		}
	}

	if !strings.Contains(lines[0], "make buildok") {
		t.Errorf("line 0 = %q, want sanitized build command", lines[0])
	}
	if !strings.Contains(lines[1], "CoreTeam line2 line3") {
		t.Errorf("line 1 = %q, want bidi/line-separator sanitized value", lines[1])
	}
	if !strings.Contains(lines[2], "error: parse failed bad config") || !strings.HasSuffix(lines[2], "(error)") {
		t.Errorf("line 2 = %q, want sanitized error message", lines[2])
	}
	if !strings.Contains(lines[3], "error") || !strings.HasSuffix(lines[3], "(error)") {
		t.Errorf("line 3 = %q, want fallback error text and (error) label", lines[3])
	}
}
