package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

// A pull request whose branch another tool has checked out gets a clone of its
// own, and unpushed work in it survives being archived.
func TestExistingBranchCheckedOutElsewhereGetsItsOwnClone(t *testing.T) {
	ctx := context.Background()
	repo := pullRequestFixture(t)
	pushed := gitOutput(t, repo, "rev-parse", trackingRef)
	// The other tool goes on in the checkout, with a commit it did not push.
	gitOutput(t, repo, "checkout", "-q", pullRequestBranch)
	gitOutput(t, repo, "commit", "-q", "--allow-empty", "-m", "theirs, not pushed")
	theirs := gitOutput(t, repo, "rev-parse", "HEAD")
	hook := filepath.Join(repo, ".git", "hooks", "pre-commit")
	if err := os.MkdirAll(filepath.Dir(hook), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	mgr, base := NewManager(zerolog.Nop()), filepath.Join(t.TempDir(), "worktrees")
	result, err := mgr.CreateFromExistingBranch(ctx, CreateFromExistingBranchOpts{
		RepoPath: repo, WorktreeBaseDir: base, RepoName: "my-repo", BranchName: pullRequestBranch,
	})
	if err != nil {
		t.Fatalf("CreateFromExistingBranch: %v", err)
	}
	clone := result.WorktreePath
	if !result.IsOwnClone {
		t.Fatal("the result does not say that it is a clone")
	}
	is := func(want, dir string, args ...string) {
		t.Helper()
		if got := gitOutput(t, dir, args...); got != want {
			t.Errorf("git %s = %q, want %q", strings.Join(args, " "), got, want)
		}
	}
	is(pushed, clone, "rev-parse", "HEAD")
	is(pullRequestBranch, clone, "branch", "--show-current")
	is(gitOutput(t, repo, "remote", "get-url", "origin"), clone, "remote", "get-url", "origin")
	is("test@test.com", clone, "config", "user.email")
	is("origin/"+pullRequestBranch, clone, "rev-parse", "--abbrev-ref", "@{u}")
	is("", clone, "status", "--porcelain")
	is(theirs, repo, "rev-parse", pullRequestBranch)
	if info, err := os.Stat(filepath.Join(clone, ".git", "hooks", "pre-commit")); err != nil || info.Mode().Perm()&0o100 == 0 {
		t.Errorf("the checkout's git hook did not come along: %v", err)
	}

	gitOutput(t, clone, "commit", "-q", "--allow-empty", "-m", "ours")
	gitOutput(t, clone, "push", "-q", "origin", "HEAD")
	gitOutput(t, clone, "commit", "-q", "--allow-empty", "-m", "ours, not pushed")
	ours := gitOutput(t, clone, "rev-parse", "HEAD")

	if err := mgr.Archive(ctx, "my-repo", base, clone); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	if _, err := os.Stat(clone); !os.IsNotExist(err) {
		t.Fatalf("the clone is still there: %v", err)
	}
	if _, err := mgr.Resurrect(ctx, ResurrectOpts{
		RepoPath: repo, WorktreePath: clone, BranchName: pullRequestBranch, BaseBranch: "main", IsOwnClone: true,
	}); err != nil {
		t.Fatalf("Resurrect: %v", err)
	}
	is(ours, clone, "rev-parse", "HEAD")
	is(pullRequestBranch, clone, "branch", "--show-current")
	is("", repo, "for-each-ref", "refs/bossd/kept")
	is(theirs, repo, "rev-parse", pullRequestBranch)
}
