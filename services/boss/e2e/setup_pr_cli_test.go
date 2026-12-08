package e2e_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/recurser/boss/internal/adapter/realstackrpc"
	"github.com/recurser/boss/internal/clitest"
	"github.com/recurser/boss/internal/realstack"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/projectconfig"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func setupGitRead(t *testing.T, dir string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = append(realstack.BaseEnv(os.Environ()), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}
func TestJourney_SetupPR_Parity_BossInit_AC271801_AC271803(t *testing.T) { runSetupPRParity(t) }
func runSetupPRParity(t *testing.T) {
	h := clitest.New(t)
	repo := realstack.InitRepo(t, h.Stack.Home(), "widgets")
	origin := strings.TrimSpace(setupGitRead(t, repo, "remote", "get-url", "origin"))
	const url = "https://github.com/acme/widgets.git"
	realstack.Git(t, repo, "remote", "set-url", "origin", url)
	skills := []byte("{\"commands\":{\"test\":\"make widget-test\"},\"trackerConfig\":{\"linear\":{\"team\":\"Widgets\"}}}\n")
	if err := os.WriteFile(filepath.Join(repo, ".boss-skills.json"), skills, 0600); err != nil {
		t.Fatal(err)
	}
	registered, err := h.Stack.Client().RegisterRepo(t.Context(), realstackrpc.Request(&pb.RegisterRepoRequest{LocalPath: repo, DisplayName: "widgets", DefaultBaseBranch: "main", WorktreeBaseDir: filepath.Join(h.Stack.Home(), "worktrees"), IsTrusted: proto.Bool(true)}))
	if err != nil {
		t.Fatal(err)
	}
	id := registered.Msg.GetRepo().GetId()
	realstack.Git(t, repo, "config", "url."+origin+".insteadOf", url)
	_, err = h.Stack.Client().UpdateRepo(t.Context(), realstackrpc.Request(&pb.UpdateRepoRequest{Id: id, SetupScript: proto.String("echo setup"), MergeStrategy: proto.String("squash"), CanAutoMerge: proto.Bool(false), CanAutoRepair: proto.Bool(false)}))
	if err != nil {
		t.Fatal(err)
	}
	stage, _ := projectconfig.DefaultFactoryStages().Lookup("verify")
	_, err = h.Stack.Client().CreateCronJob(t.Context(), realstackrpc.Request(&pb.CreateCronJobRequest{RepoId: id, Name: "parity-verify", Prompt: stage.Prompt("stub"), AgentName: "stub", Schedule: "0 0 1 1 *", IsEnabled: true}))
	if err != nil {
		t.Fatal(err)
	}
	body := "Share this repository's Bossanova setup:\n\n- `.boss-project.json`\n- `.boss-skills.json`\n\nTeammates get this setup when they register the repository and apply `.boss-project.json`. Repository trust is never committed. Cron jobs follow the file's daemon entries, pinned to the exporting daemon; add an entry for another daemon to run them there.\n"
	h.Stack.SetGHResponses(t, []realstack.GHResponse{{Args: []string{"pr", "create", "--repo", "acme/widgets", "--head", "bossanova/setup", "--base", "main", "--title", "Set up Bossanova", "--body", body}, Stdout: "https://github.com/acme/widgets/pull/42\n"}})
	before := setupGitRead(t, repo, "status", "--porcelain")
	out := h.Run("init", "--setup-pr", "--dir", repo, "--json")
	if !out.Success() {
		t.Fatalf("setup PR: %s %s", out.Stdout, out.Stderr)
	}
	var result pb.OpenSetupPRResponse
	if err := protojson.Unmarshal([]byte(out.Stdout), &result); err != nil {
		t.Fatal(err)
	}
	if result.GetOutcome() != pb.SetupPROutcome_SETUP_PR_OUTCOME_CREATED {
		t.Fatalf("outcome=%v", result.GetOutcome())
	}
	if got := setupGitRead(t, repo, "status", "--porcelain"); got != before {
		t.Fatalf("checkout changed: %s -> %s", before, got)
	}
	clone := filepath.Join(t.TempDir(), "clone")
	realstack.Git(t, repo, "clone", "--branch", "bossanova/setup", origin, clone)
	realstack.Git(t, clone, "remote", "set-url", "origin", url)
	data, err := os.ReadFile(filepath.Join(clone, projectconfig.FileName))
	if err != nil {
		t.Fatal(err)
	}
	exported := h.Run("project", "export", "--dir", repo)
	if !exported.Success() || string(data) != exported.Stdout {
		t.Fatalf("export mismatch: %s\n%s\n%s", data, exported.Stdout, exported.Stderr)
	}
	cfg, _, err := projectconfig.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Daemons) == 0 || cfg.Daemons[0].DaemonID == nil || len(cfg.Crons) == 0 {
		t.Fatal("missing pinned daemon and cron")
	}
	second := clitest.New(t)
	_, err = second.Stack.Client().RegisterRepo(t.Context(), realstackrpc.Request(&pb.RegisterRepoRequest{LocalPath: clone, DisplayName: "widgets", DefaultBaseBranch: "main", WorktreeBaseDir: filepath.Join(second.Stack.Home(), "worktrees")}))
	if err != nil {
		t.Fatal(err)
	}
	applied := second.Run("project", "apply", "--dir", clone, "--allow-branch", "--yes")
	if !applied.Success() {
		t.Fatalf("apply: %s %s", applied.Stdout, applied.Stderr)
	}
	first := h.Run("init", "--show", "--json", "--dir", repo)
	next := second.Run("init", "--show", "--json", "--dir", clone)
	if !first.Success() || !next.Success() {
		t.Fatalf("show: %+v %+v", first, next)
	}
	var a, b pb.GetRepoSetupResponse
	if err := protojson.Unmarshal([]byte(first.Stdout), &a); err != nil {
		t.Fatal(err)
	}
	if err := protojson.Unmarshal([]byte(next.Stdout), &b); err != nil {
		t.Fatal(err)
	}
	byKey := map[string]*pb.RepoSetupField{}
	for _, f := range b.GetFields() {
		byKey[f.GetKey()] = f
	}
	compared := map[string]bool{}
	for _, f := range a.GetFields() {
		other := byKey[f.GetKey()]
		if other == nil {
			t.Fatalf("missing %s", f.GetKey())
		}
		switch f.GetKey() {
		case "is_trusted":
			if other.GetValue() != "false" {
				t.Fatal("trust exported")
			}
			continue
		case "stages":
			if other.GetValue() != "" {
				t.Fatal("pinned stages applied to another daemon")
			}
			continue
		}
		if f.GetValue() != other.GetValue() || f.GetSource() != other.GetSource() {
			t.Fatalf("%s differs: %v != %v", f.GetKey(), f, other)
		}
		compared[f.GetKey()] = true
	}
	for _, key := range []string{"setup_script", "merge_strategy", "tracker_team", "command_test"} {
		if !compared[key] {
			t.Fatalf("comparison omitted %s", key)
		}
	}
}

func TestJourney_SetupPR_Include_BossInit_AC268401_AC268402(t *testing.T) {
	h := clitest.New(t)
	repo := realstack.InitRepo(t, h.Stack.Home(), "widgets")
	origin := strings.TrimSpace(setupGitRead(t, repo, "remote", "get-url", "origin"))
	const url = "https://github.com/acme/widgets.git"
	realstack.Git(t, repo, "remote", "set-url", "origin", url)
	_, err := h.Stack.Client().RegisterRepo(t.Context(), realstackrpc.Request(&pb.RegisterRepoRequest{LocalPath: repo, DisplayName: "widgets", DefaultBaseBranch: "main", WorktreeBaseDir: filepath.Join(h.Stack.Home(), "worktrees"), IsTrusted: proto.Bool(true)}))
	if err != nil {
		t.Fatal(err)
	}
	realstack.Git(t, repo, "config", "url."+origin+".insteadOf", url)
	const script = "scripts/serve.sh"
	if err = os.MkdirAll(filepath.Join(repo, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(repo, script), []byte("#!/bin/sh\nexec make serve\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "Share this repository's Bossanova setup:\n\n- `.boss-project.json`\n- `" + script + "`\n\nTeammates get this setup when they register the repository and apply `.boss-project.json`. Repository trust is never committed. Cron jobs follow the file's daemon entries, pinned to the exporting daemon; add an entry for another daemon to run them there.\n"
	h.Stack.SetGHResponses(t, []realstack.GHResponse{{Args: []string{"pr", "create", "--repo", "acme/widgets", "--head", "bossanova/setup", "--base", "main", "--title", "Set up Bossanova", "--body", body}, Stdout: "https://github.com/acme/widgets/pull/42\n"}})
	open := func(args ...string) *pb.OpenSetupPRResponse {
		t.Helper()
		out := h.Run(append([]string{"init", "--setup-pr", "--dir", repo, "--json"}, args...)...)
		if !out.Success() {
			t.Fatalf("setup PR %v: %s %s", args, out.Stdout, out.Stderr)
		}
		var result pb.OpenSetupPRResponse
		if err := protojson.Unmarshal([]byte(out.Stdout), &result); err != nil {
			t.Fatal(err)
		}
		return &result
	}
	if got := open("--include", script); got.GetOutcome() != pb.SetupPROutcome_SETUP_PR_OUTCOME_CREATED {
		t.Fatalf("first: %v", got)
	}
	tree := setupGitRead(t, origin, "ls-tree", "bossanova/setup", "--", ".boss-project.json", script)
	if !strings.Contains(tree, "100644 blob") || !strings.Contains(tree, "100755 blob") || !strings.Contains(tree, script) {
		t.Fatalf("setup tree: %s", tree)
	}
	tip := setupGitRead(t, origin, "rev-parse", "refs/heads/bossanova/setup")
	refused := open()
	if refused.GetOutcome() != pb.SetupPROutcome_SETUP_PR_OUTCOME_NEEDS_INCLUDES || strings.Join(refused.GetCarriedPaths(), ",") != script {
		t.Fatalf("unnamed carried file: %v", refused)
	}
	if got := setupGitRead(t, origin, "rev-parse", "refs/heads/bossanova/setup"); got != tip {
		t.Fatalf("refusal moved the setup branch: %s -> %s", tip, got)
	}
	kept := open("--include", script)
	if kept.GetOutcome() == pb.SetupPROutcome_SETUP_PR_OUTCOME_NEEDS_INCLUDES || !slices.Contains(kept.GetFilePaths(), script) {
		t.Fatalf("named carried file: %v", kept)
	}
	if !strings.Contains(setupGitRead(t, origin, "ls-tree", "bossanova/setup", "--", script), "100755 blob") {
		t.Fatal("named carried file left the setup branch")
	}
}
