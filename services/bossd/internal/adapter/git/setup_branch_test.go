package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/recurser/bossd/internal/setuppr"
	"github.com/rs/zerolog"
)

func TestCommitSetupBranchRefusesTrackedSymlink(t *testing.T) {
	repo := initTestRepo(t)
	commitFile(t, repo, "skills.json", "{}\n")
	if err := os.Symlink("skills.json", filepath.Join(repo, ".boss-skills.json")); err != nil {
		t.Fatal(err)
	}
	gitOutput(t, repo, "add", ".boss-skills.json")
	gitOutput(t, repo, "commit", "-m", "link skills")
	gitOutput(t, repo, "push", "origin", "main")
	before := gitOutput(t, repo, "status", "--porcelain")
	_, err := NewManager(zerolog.Nop()).CommitSetupBranch(t.Context(), setuppr.CommitOptions{
		RepoPath: repo, BaseBranch: "main", Branch: setuppr.BranchName, Message: "Set up Bossanova",
		Files: setuppr.ChangeSet{{Path: ".boss-skills.json", Content: []byte("{\"live\":true}\n")}},
	})
	if !errors.Is(err, setuppr.ErrPrecondition) {
		t.Fatalf("symlink accepted: %v", err)
	}
	if got := gitOutput(t, repo, "status", "--porcelain"); got != before {
		t.Fatalf("checkout changed: %q", got)
	}
}

func TestCommitSetupBranch_BossInit_AC271801(t *testing.T) {
	repo := initTestRepo(t)
	commitFile(t, repo, ".gitignore", "ignored.json\n")
	gitOutput(t, repo, "push", "origin", "main")
	if err := os.WriteFile(filepath.Join(repo, "local.txt"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	gitOutput(t, repo, "add", "local.txt")
	before := gitOutput(t, repo, "status", "--porcelain")
	head := gitOutput(t, repo, "rev-parse", "HEAD")
	branch := gitOutput(t, repo, "branch", "--show-current")
	worktrees := gitOutput(t, repo, "worktree", "list", "--porcelain")
	mgr := NewManager(zerolog.Nop())
	opts := setuppr.CommitOptions{RepoPath: repo, BaseBranch: "main", Branch: setuppr.BranchName, Message: "Set up Bossanova", Files: setuppr.ChangeSet{{Path: ".boss-project.json", Content: []byte("{}\n")}, {Path: "ignored.json", Content: []byte("{}")}}}
	first, err := mgr.CommitSetupBranch(t.Context(), opts)
	if err != nil || !first.IsChanged || !first.IsPushed || len(first.Skipped) != 1 {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	origin := gitOutput(t, repo, "remote", "get-url", "origin")
	if got := gitOutput(t, origin, "show", setuppr.BranchName+":.boss-project.json"); got != "{}" {
		t.Fatalf("file=%q", got)
	}
	second, err := mgr.CommitSetupBranch(t.Context(), opts)
	if err != nil || !second.IsChanged || second.IsPushed {
		t.Fatalf("same=%+v err=%v", second, err)
	}
	opts.Files[0].Content = []byte("{\"changed\":true}\n")
	third, err := mgr.CommitSetupBranch(t.Context(), opts)
	if err != nil || !third.IsPushed {
		t.Fatalf("changed=%+v err=%v", third, err)
	}
	mgr.beforeSetupPush = func() { gitOutput(t, origin, "update-ref", "refs/heads/"+setuppr.BranchName, head) }
	opts.Files[0].Content = []byte("{\"racing\":true}\n")
	if _, err = mgr.CommitSetupBranch(t.Context(), opts); err == nil {
		t.Fatal("moved remote accepted")
	}
	if got := gitOutput(t, origin, "rev-parse", setuppr.BranchName); got != head {
		t.Fatalf("overwrote peer: %s", got)
	}
	for _, check := range []struct {
		args []string
		want string
	}{
		{[]string{"status", "--porcelain"}, before}, {[]string{"rev-parse", "HEAD"}, head}, {[]string{"branch", "--show-current"}, branch}, {[]string{"worktree", "list", "--porcelain"}, worktrees},
	} {
		if got := gitOutput(t, repo, check.args...); got != check.want {
			t.Fatalf("%v: %q != %q", check.args, got, check.want)
		}
	}
}

func TestCommitSetupBranchAlreadyOnBase(t *testing.T) {
	repo := initTestRepo(t)
	commitFile(t, repo, ".boss-project.json", "{}\n")
	gitOutput(t, repo, "push", "origin", "main")
	got, err := NewManager(zerolog.Nop()).CommitSetupBranch(t.Context(), setuppr.CommitOptions{RepoPath: repo, BaseBranch: "main", Branch: setuppr.BranchName, Files: setuppr.ChangeSet{{Path: ".boss-project.json", Content: []byte("{}\n")}}})
	if err != nil || got.IsChanged || got.IsPushed {
		t.Fatalf("result=%+v error=%v", got, err)
	}
}

func TestCommitSetupBranchRefusesAllIgnoredFiles(t *testing.T) {
	repo := initTestRepo(t)
	commitFile(t, repo, ".gitignore", ".boss-project.json\n.boss-skills.json\n")
	gitOutput(t, repo, "push", "origin", "main")
	result, err := NewManager(zerolog.Nop()).CommitSetupBranch(t.Context(), setuppr.CommitOptions{
		RepoPath: repo, BaseBranch: "main", Branch: setuppr.BranchName, Message: "Set up Bossanova",
		Files: setuppr.ChangeSet{{Path: ".boss-project.json", Content: []byte("{}")}, {Path: ".boss-skills.json", Content: []byte("{}")}},
	})
	if !errors.Is(err, setuppr.ErrPrecondition) || result.IsPushed || len(result.Skipped) != 2 {
		t.Fatalf("ignored files reported current: result=%+v err=%v", result, err)
	}
}

func TestCommitSetupBranchSuppressesHooks(t *testing.T) {
	repo := initTestRepo(t)
	hooks := t.TempDir()
	marker := filepath.Join(t.TempDir(), "hook-ran")
	for _, name := range []string{"post-checkout", "prepare-commit-msg", "post-commit", "pre-push", "reference-transaction"} {
		body := fmt.Sprintf("#!/bin/sh\nprintf executed > %q\nexit 1\n", marker)
		if err := os.WriteFile(filepath.Join(hooks, name), []byte(body), 0755); err != nil {
			t.Fatal(err)
		}
	}
	gitOutput(t, repo, "config", "core.hooksPath", hooks)
	result, err := NewManager(zerolog.Nop()).CommitSetupBranch(t.Context(), setuppr.CommitOptions{
		RepoPath: repo, BaseBranch: "main", Branch: setuppr.BranchName, Message: "Set up Bossanova",
		Files: setuppr.ChangeSet{{Path: ".boss-project.json", Content: []byte("{}")}},
	})
	if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("repository hook ran: %v", statErr)
	}
	if err != nil || !result.IsPushed {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

func TestCommitSetupBranchInclude_BossInit_AC268401(t *testing.T) {
	repo := initTestRepo(t)
	if err := os.MkdirAll(filepath.Join(repo, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "scripts", "setup.sh"), []byte("#!/bin/sh\necho ready\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := gitOutput(t, repo, "status", "--porcelain")
	collect := func(include []string) setuppr.ChangeSet {
		files, _, err := setuppr.Collect(t.Context(), []setuppr.Source{
			func(context.Context) (setuppr.ChangeSet, []string, error) {
				return setuppr.ChangeSet{{Path: ".boss-project.json", Content: []byte("{}\n")}}, nil, nil
			},
			setuppr.IncludeSource(repo, include),
		})
		if err != nil {
			t.Fatal(err)
		}
		return files
	}
	mgr := NewManager(zerolog.Nop())
	opts := setuppr.CommitOptions{RepoPath: repo, BaseBranch: "main", Branch: setuppr.BranchName, Message: "Set up Bossanova", Files: collect([]string{"scripts/setup.sh"})}
	first, err := mgr.CommitSetupBranch(t.Context(), opts)
	if err != nil || !first.IsPushed {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	origin := gitOutput(t, repo, "remote", "get-url", "origin")
	if got := gitOutput(t, origin, "show", setuppr.BranchName+":scripts/setup.sh"); got != "#!/bin/sh\necho ready" {
		t.Fatalf("included file=%q", got)
	}
	again, err := mgr.CommitSetupBranch(t.Context(), opts)
	if err != nil || again.IsPushed {
		t.Fatalf("re-run with the same includes pushed: %+v err=%v", again, err)
	}
	opts.Files = collect(nil)
	dropped, err := mgr.CommitSetupBranch(t.Context(), opts)
	if err != nil || !dropped.IsPushed {
		t.Fatalf("re-run without includes=%+v err=%v", dropped, err)
	}
	if files := gitOutput(t, origin, "ls-tree", "-r", "--name-only", setuppr.BranchName); strings.Contains(files, "scripts/setup.sh") {
		t.Fatalf("branch kept a file the caller stopped naming: %s", files)
	}
	if got := gitOutput(t, repo, "status", "--porcelain"); got != before {
		t.Fatalf("checkout changed: %q", got)
	}
}

func TestCommitSetupBranchKeepsIncludedExecutableBit(t *testing.T) {
	repo := initTestRepo(t)
	for name, perm := range map[string]os.FileMode{"serve.sh": 0o700, "notes.txt": 0o600} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte("#!/bin/sh\n"), perm); err != nil {
			t.Fatal(err)
		}
	}
	files, _, err := setuppr.Collect(t.Context(), []setuppr.Source{setuppr.IncludeSource(repo, []string{"serve.sh", "notes.txt"})})
	if err != nil {
		t.Fatal(err)
	}
	result, err := NewManager(zerolog.Nop()).CommitSetupBranch(t.Context(), setuppr.CommitOptions{RepoPath: repo, BaseBranch: "main", Branch: setuppr.BranchName, Message: "Set up Bossanova", Files: files})
	if err != nil || !result.IsPushed {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	origin := gitOutput(t, repo, "remote", "get-url", "origin")
	for name, want := range map[string]string{"serve.sh": "100755", "notes.txt": "100644"} {
		if got := strings.Fields(gitOutput(t, origin, "ls-tree", setuppr.BranchName, name)); len(got) == 0 || got[0] != want {
			t.Fatalf("%s mode=%v, want %s", name, got, want)
		}
	}
}

func TestSetupBranchFilesSurvivesMergesAndFollowUps(t *testing.T) {
	repo := initTestRepo(t)
	mgr := NewManager(zerolog.Nop())
	if got, err := mgr.SetupBranchFiles(t.Context(), repo, "main", setuppr.BranchName); err != nil || got != nil {
		t.Fatalf("absent branch: files=%v err=%v", got, err)
	}
	commitFile(t, repo, "base.txt", "base\n")
	gitOutput(t, repo, "push", "origin", "main")
	script := setuppr.File{Path: "scripts/serve me.sh", Content: []byte("#!/bin/sh\n"), IsExecutable: true}
	files := setuppr.ChangeSet{{Path: ".boss-project.json", Content: []byte("{}\n")}, script}
	if _, err := mgr.CommitSetupBranch(t.Context(), setuppr.CommitOptions{RepoPath: repo, BaseBranch: "main", Branch: setuppr.BranchName, Message: "Set up Bossanova", Files: files}); err != nil {
		t.Fatal(err)
	}
	gitOutput(t, repo, "fetch", "origin", setuppr.BranchName)
	gitOutput(t, repo, "checkout", "-b", "setup-work", "FETCH_HEAD")
	gitOutput(t, repo, "checkout", "main")
	commitFile(t, repo, "later.txt", "later\n")
	gitOutput(t, repo, "push", "origin", "main")
	gitOutput(t, repo, "checkout", "setup-work")
	gitOutput(t, repo, "merge", "--no-edit", "main")
	commitFile(t, repo, ".boss-project.json", "{\"next\":true}\n")
	gitOutput(t, repo, "push", "origin", "setup-work:"+setuppr.BranchName)
	got, err := mgr.SetupBranchFiles(t.Context(), repo, "main", setuppr.BranchName)
	if err != nil || strings.Join(got, ",") != ".boss-project.json,scripts/serve me.sh" {
		t.Fatalf("after merge and follow-up: files=%q err=%v", got, err)
	}
	gitOutput(t, repo, "checkout", "main")
	if err = os.MkdirAll(filepath.Join(repo, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(repo, script.Path), script.Content, 0o755); err != nil {
		t.Fatal(err)
	}
	gitOutput(t, repo, "add", script.Path)
	gitOutput(t, repo, "commit", "-m", "squash setup")
	gitOutput(t, repo, "push", "origin", "main")
	got, err = mgr.SetupBranchFiles(t.Context(), repo, "main", setuppr.BranchName)
	if err != nil || strings.Join(got, ",") != ".boss-project.json" {
		t.Fatalf("after the base took the script: files=%q err=%v", got, err)
	}
}

func TestSetupBranchFilesForgetsASquashMergedTip(t *testing.T) {
	repo := initTestRepo(t)
	mgr := NewManager(zerolog.Nop())
	files := setuppr.ChangeSet{{Path: ".boss-project.json", Content: []byte("{}\n")}, {Path: "setup.sh", Content: []byte("#!/bin/sh\n")}}
	if _, err := mgr.CommitSetupBranch(t.Context(), setuppr.CommitOptions{RepoPath: repo, BaseBranch: "main", Branch: setuppr.BranchName, Message: "Set up Bossanova", Files: files}); err != nil {
		t.Fatal(err)
	}
	gitOutput(t, repo, "fetch", "origin", setuppr.BranchName)
	gitOutput(t, repo, "merge", "--squash", "FETCH_HEAD")
	gitOutput(t, repo, "commit", "-m", "Set up Bossanova (squashed)")
	commitFile(t, repo, "setup.sh", "#!/bin/sh\necho later\n")
	gitOutput(t, repo, "push", "origin", "main")
	got, err := mgr.SetupBranchFiles(t.Context(), repo, "main", setuppr.BranchName)
	if err != nil || len(got) != 0 {
		t.Fatalf("a merged setup branch still carries files=%q err=%v", got, err)
	}
}
