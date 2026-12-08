package skills

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"
)

type initSetupPRFake struct {
	Client
	repos   []*pb.Repo
	result  *pb.OpenSetupPRResponse
	calls   int
	include []string
}

func (f *initSetupPRFake) ListRepos(context.Context) ([]*pb.Repo, error) { return f.repos, nil }
func (f *initSetupPRFake) OpenSetupPR(_ context.Context, id string, include []string) (*pb.OpenSetupPRResponse, error) {
	f.calls++
	f.include = include
	return f.result, nil
}
func TestSetupPR_BossInit_AC271802(t *testing.T) {
	dir := initGitRepo(t)
	main, err := MainCheckout(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		outcome pb.SetupPROutcome
		text    string
	}{
		{pb.SetupPROutcome_SETUP_PR_OUTCOME_CREATED, "Opened"}, {pb.SetupPROutcome_SETUP_PR_OUTCOME_UPDATED, "Updated"}, {pb.SetupPROutcome_SETUP_PR_OUTCOME_CURRENT, "already carries"}, {pb.SetupPROutcome_SETUP_PR_OUTCOME_UP_TO_DATE, "Nothing to commit"},
	} {
		for _, asJSON := range []bool{false, true} {
			fake := &initSetupPRFake{repos: []*pb.Repo{{Id: "r", LocalPath: main, DefaultBaseBranch: "main"}}, result: &pb.OpenSetupPRResponse{Outcome: tc.outcome, PrUrl: "https://github.com/acme/widgets/pull/42", FilePaths: []string{".boss-project.json"}}}
			g := New(func(*cobra.Command) (Client, error) { return fake, nil }, Config{})
			cmd := g.initCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			args := []string{"--setup-pr", "--dir", dir}
			if asJSON {
				args = append(args, "--json")
			}
			cmd.SetArgs(args)
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			want := tc.text
			if asJSON {
				want = tc.outcome.String()
			}
			if fake.calls != 1 || !strings.Contains(out.String(), want) {
				t.Fatalf("out=%s calls=%d", out.String(), fake.calls)
			}
		}
	}
	for _, flag := range []string{"--force", "--show", "--register", "--cron=build"} {
		called := false
		g := New(func(*cobra.Command) (Client, error) { called = true; return &initSetupPRFake{}, nil }, Config{})
		cmd := g.initCmd()
		cmd.SetArgs([]string{"--setup-pr", flag})
		if err := cmd.Execute(); err == nil || called {
			t.Fatalf("%s err=%v called=%v", flag, err, called)
		}
	}
}

func TestSetupPRInclude_BossInit_AC268401(t *testing.T) {
	dir := initGitRepo(t)
	main, err := MainCheckout(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	fake := &initSetupPRFake{repos: []*pb.Repo{{Id: "r", LocalPath: main, DefaultBaseBranch: "main"}}, result: &pb.OpenSetupPRResponse{Outcome: pb.SetupPROutcome_SETUP_PR_OUTCOME_CREATED, FilePaths: []string{".boss-project.json", "scripts/setup.sh", "docs/serve.md"}}}
	g := New(func(*cobra.Command) (Client, error) { return fake, nil }, Config{})
	cmd := g.initCmd()
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"--setup-pr", "--dir", dir, "--include", "scripts/setup.sh", "--include", "docs/serve.md"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if want := []string{"scripts/setup.sh", "docs/serve.md"}; fake.calls != 1 || !slices.Equal(fake.include, want) {
		t.Fatalf("calls=%d include=%v", fake.calls, fake.include)
	}
	for _, args := range [][]string{{"--include", "scripts/setup.sh"}, {"--show", "--include", "scripts/setup.sh"}} {
		called := false
		g := New(func(*cobra.Command) (Client, error) { called = true; return &initSetupPRFake{}, nil }, Config{})
		cmd := g.initCmd()
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		cmd.SetArgs(append(args, "--dir", dir))
		if err := cmd.Execute(); err == nil || called {
			t.Fatalf("%v err=%v called=%v", args, err, called)
		}
	}
}

func TestSetupPRNeedsIncludes_BossInit_AC268402(t *testing.T) {
	dir := initGitRepo(t)
	main, err := MainCheckout(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	result := &pb.OpenSetupPRResponse{Outcome: pb.SetupPROutcome_SETUP_PR_OUTCOME_NEEDS_INCLUDES, BranchName: "bossanova/setup", CarriedPaths: []string{"scripts/serve.sh", "docs/setup.md"}, Warnings: []string{"gone.sh dropped"}}
	for _, asJSON := range []bool{false, true} {
		fake := &initSetupPRFake{repos: []*pb.Repo{{Id: "r", LocalPath: main, DefaultBaseBranch: "main"}}, result: result}
		g := New(func(*cobra.Command) (Client, error) { return fake, nil }, Config{})
		cmd := g.initCmd()
		var out, errOut bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&errOut)
		args := []string{"--setup-pr", "--dir", dir}
		if asJSON {
			args = append(args, "--json")
		}
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("json=%v err=%v", asJSON, err)
		}
		if asJSON {
			var got pb.OpenSetupPRResponse
			if err := protojson.Unmarshal(out.Bytes(), &got); err != nil || got.GetOutcome() != result.GetOutcome() || !slices.Equal(got.GetCarriedPaths(), result.GetCarriedPaths()) {
				t.Fatalf("json=%s err=%v", out.String(), err)
			}
			continue
		}
		for _, name := range result.GetCarriedPaths() {
			if !strings.Contains(out.String(), name) {
				t.Fatalf("carried %s not shown: %s", name, out.String())
			}
		}
		if !strings.Contains(errOut.String(), "gone.sh dropped") {
			t.Fatalf("warning not shown: %s", errOut.String())
		}
	}
}

func TestSetupPRIncludeNotCommitted_BossInit_AC268401(t *testing.T) {
	dir := initGitRepo(t)
	main, err := MainCheckout(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	// A bossd that predates include_paths ignores the field and commits only config files.
	result := &pb.OpenSetupPRResponse{Outcome: pb.SetupPROutcome_SETUP_PR_OUTCOME_UPDATED, PrUrl: "https://github.com/acme/widgets/pull/42", FilePaths: []string{".boss-project.json", "scripts/setup.sh"}}
	for _, asJSON := range []bool{false, true} {
		fake := &initSetupPRFake{repos: []*pb.Repo{{Id: "r", LocalPath: main, DefaultBaseBranch: "main"}}, result: result}
		g := New(func(*cobra.Command) (Client, error) { return fake, nil }, Config{})
		cmd := g.initCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&bytes.Buffer{})
		args := []string{"--setup-pr", "--dir", dir, "--include", "scripts/setup.sh", "--include", "docs/serve.md"}
		if asJSON {
			args = append(args, "--json")
		}
		cmd.SetArgs(args)
		err := cmd.Execute()
		if err == nil || !strings.Contains(err.Error(), "docs/serve.md") || strings.Contains(err.Error(), "scripts/setup.sh") {
			t.Fatalf("json=%v err=%v", asJSON, err)
		}
		if !strings.Contains(out.String(), "pull/42") {
			t.Fatalf("json=%v result not printed: %s", asJSON, out.String())
		}
	}
}
