package git

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
