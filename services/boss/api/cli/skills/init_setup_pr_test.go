package skills

import (
	"bytes"
	"context"
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

type initSetupPRFake struct {
	Client
	repos  []*pb.Repo
	result *pb.OpenSetupPRResponse
	calls  int
}

func (f *initSetupPRFake) ListRepos(context.Context) ([]*pb.Repo, error) { return f.repos, nil }
func (f *initSetupPRFake) OpenSetupPR(_ context.Context, id string) (*pb.OpenSetupPRResponse, error) {
	f.calls++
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
