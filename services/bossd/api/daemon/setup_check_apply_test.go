package server

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/setupcheck"
)

func TestSetupCheckMainCheckoutLayouts(t *testing.T) {
	root := t.TempDir()
	main := filepath.Join(root, "main")
	setupApplyTestGit(t, root, "init", main)
	setupApplyTestGit(t, main, "commit", "--allow-empty", "-m", "initial")
	linked := filepath.Join(root, "linked")
	setupApplyTestGit(t, main, "worktree", "add", "-b", "linked", linked)
	separate := filepath.Join(root, "separate")
	setupApplyTestGit(t, root, "init", "--separate-git-dir="+filepath.Join(root, "metadata"), separate)
	setupApplyTestGit(t, separate, "commit", "--allow-empty", "-m", "initial")
	submodule := filepath.Join(main, "module")
	setupApplyTestGit(t, main, "submodule", "add", separate, "module")
	for _, tc := range []struct{ path, want string }{{main, main}, {linked, main}, {separate, separate}, {submodule, submodule}} {
		t.Run(filepath.Base(tc.path), func(t *testing.T) {
			got, err := setupCheckMainCheckout(t.Context(), tc.path)
			want, resolveErr := filepath.EvalSymlinks(tc.want)
			if err != nil || resolveErr != nil || got != want {
				t.Fatalf("main checkout = %q, %v; want %q, %v", got, err, want, resolveErr)
			}
		})
	}
	bare := filepath.Join(root, "bare")
	setupApplyTestGit(t, root, "init", "--bare", bare)
	if _, err := setupCheckMainCheckout(t.Context(), bare); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("bare repository error = %v", err)
	}
}

func setupApplyTestGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	commandArgs := append([]string{"-c", "protocol.file.allow=always", "-c", "commit.gpgsign=false", "-c", "user.name=Setup Apply Test", "-c", "user.email=setup-test@example.invalid", "-C", dir}, args...)
	cmd := exec.CommandContext(t.Context(), "git", commandArgs...)
	cmd.WaitDelay = time.Second
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
}

func TestApplySetupCheckLinkedWorktree_BossInit_AC272601(t *testing.T) {
	root := t.TempDir()
	main := filepath.Join(root, "main")
	setupApplyTestGit(t, root, "init", main)
	setupApplyTestGit(t, main, "commit", "--allow-empty", "-m", "initial")
	linked := filepath.Join(root, "linked")
	setupApplyTestGit(t, main, "worktree", "add", "-b", "linked", linked)
	srv, _, _ := newSetupCheckTestServer(t, "")
	repos := db.NewRepoStore(setupServerTestDB(t))
	srv.repos = repos
	srv.worktrees = &repoMgmtWorktree{isGitRepo: true, originURL: "https://github.com/acme/demo.git"}
	for _, outcome := range []pb.SetupCheckApplyOutcome{pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_APPLIED, pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_ALREADY_OK} {
		resp, err := srv.ApplySetupCheck(t.Context(), connect.NewRequest(&pb.ApplySetupCheckRequest{CheckId: "repo-registered", WorkspacePath: linked}))
		if err != nil || resp.Msg.GetOutcome() != outcome {
			t.Fatalf("apply = %v, %v; want %v", resp, err, outcome)
		}
		report, err := srv.ListSetupChecks(t.Context(), connect.NewRequest(&pb.ListSetupChecksRequest{WorkspacePath: linked}))
		if err != nil {
			t.Fatal(err)
		}
		if report.Msg.GetRepoId() != resp.Msg.GetRepoId() || findProtoCheck(t, report.Msg.GetChecks(), "repo-registered").GetStatus() != pb.SetupCheckStatus_SETUP_CHECK_STATUS_OK {
			t.Fatalf("check disagrees with apply: %v", report.Msg)
		}
	}
	rows, err := repos.List(t.Context())
	if err != nil || len(rows) != 1 || rows[0].LocalPath != canonicalWorkspacePath(main) || rows[0].IsTrusted {
		t.Fatalf("registered repos = %v, %v", rows, err)
	}
}

func TestApplySetupCheckRegistration_BossInit_AC272601_AC272602(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), "git", "init", dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %s %v", out, err)
	}
	srv, _, _ := newSetupCheckTestServer(t, "")
	database := setupServerTestDB(t)
	repos := db.NewRepoStore(database)
	srv.repos = repos
	srv.worktrees = &repoMgmtWorktree{isGitRepo: true, originURL: "https://github.com/acme/demo.git"}
	var wg sync.WaitGroup
	results := make(chan *pb.ApplySetupCheckResponse, 2)
	errors := make(chan error, 2)
	for range 2 {
		wg.Go(func() {
			resp, err := srv.ApplySetupCheck(t.Context(), connect.NewRequest(&pb.ApplySetupCheckRequest{CheckId: "repo-registered", WorkspacePath: dir}))
			if err != nil {
				errors <- err
				return
			}
			results <- resp.Msg
		})
	}
	wg.Wait()
	close(results)
	close(errors)
	for err := range errors {
		t.Errorf("apply: %v", err)
	}
	outcomes := map[pb.SetupCheckApplyOutcome]int{}
	for resp := range results {
		outcomes[resp.GetOutcome()]++
		if resp.GetCheck().GetStatus() != pb.SetupCheckStatus_SETUP_CHECK_STATUS_OK {
			t.Errorf("check not OK: %v", resp)
		}
	}
	if outcomes[pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_APPLIED] != 1 || outcomes[pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_ALREADY_OK] != 1 {
		t.Fatalf("outcomes = %v", outcomes)
	}
	rows, err := repos.List(t.Context())
	if err != nil || len(rows) != 1 {
		t.Fatalf("repos = %v %v", rows, err)
	}
	if rows[0].IsTrusted {
		t.Fatal("registration granted trust")
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].LocalPath != resolved {
		t.Errorf("path = %q, want %q", rows[0].LocalPath, resolved)
	}
	report, err := srv.ListSetupChecks(t.Context(), connect.NewRequest(&pb.ListSetupChecksRequest{WorkspacePath: dir}))
	if err != nil {
		t.Fatal(err)
	}
	if findProtoCheck(t, report.Msg.GetChecks(), "repo-registered").GetStatus() != pb.SetupCheckStatus_SETUP_CHECK_STATUS_OK {
		t.Fatal("registration absent from report")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != ".git" {
		t.Fatalf("apply wrote checkout files: %v", entries)
	}
}

func TestApplySetupCheckRefusals_BossInit_AC272603(t *testing.T) {
	dir := t.TempDir()
	srv, repos, crons := newSetupCheckTestServer(t, dir)
	srv.setupProbes.GHAuth = func(context.Context) *pb.RepairDoctorCheck {
		return &pb.RepairDoctorCheck{Detail: "not authenticated; gh auth login"}
	}
	srv.setupProbes.Skills = func(context.Context) setupcheck.SkillsFact {
		return setupcheck.SkillsFact{State: setupcheck.SkillsOutdated}
	}
	for _, tc := range []struct {
		id        string
		outcome   pb.SetupCheckApplyOutcome
		workspace string
	}{
		{"setup-script", pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_REFUSED_AGENT_TASK, dir},
		{"skills-current", pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_REFUSED_RUN_COMMAND, dir},
		{"gh-auth", pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_REFUSED_NEEDS_HUMAN, dir},
		{"repo-trusted", pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_REFUSED_NEEDS_HUMAN, dir},
		{"repo-trusted", pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_REFUSED_BLOCKED, t.TempDir()},
		{"repo-registered", pb.SetupCheckApplyOutcome_SETUP_CHECK_APPLY_OUTCOME_REFUSED_BLOCKED, ""},
	} {
		t.Run(tc.id+tc.workspace, func(t *testing.T) {
			resp, err := srv.ApplySetupCheck(t.Context(), connect.NewRequest(&pb.ApplySetupCheckRequest{CheckId: tc.id, WorkspacePath: tc.workspace}))
			if err != nil {
				t.Fatal(err)
			}
			if resp.Msg.GetOutcome() != tc.outcome || resp.Msg.GetFix() == nil {
				t.Fatalf("response = %v", resp.Msg)
			}
		})
	}
	if len(repos.repos) != 1 || len(crons.rows) != 1 {
		t.Fatal("refusal changed rows")
	}
}

func TestApplySetupCheckValidation(t *testing.T) {
	srv, _, _ := newSetupCheckTestServer(t, t.TempDir())
	for _, tc := range []struct {
		req  *pb.ApplySetupCheckRequest
		code connect.Code
	}{
		{&pb.ApplySetupCheckRequest{}, connect.CodeInvalidArgument},
		{&pb.ApplySetupCheckRequest{CheckId: "unknown"}, connect.CodeNotFound},
		{&pb.ApplySetupCheckRequest{CheckId: "repo-registered", RepoId: "r", WorkspacePath: "/tmp"}, connect.CodeInvalidArgument},
	} {
		_, err := srv.ApplySetupCheck(t.Context(), connect.NewRequest(tc.req))
		if connect.CodeOf(err) != tc.code {
			t.Errorf("error = %v, want %v", err, tc.code)
		}
	}
	want := setupcheck.ApplierIDs()
	got := []string{}
	for id := range srv.setupCheckAppliers() {
		got = append(got, id)
	}
	sort.Strings(got)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("appliers = %v want %v", got, want)
	}
}
