package git

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

const (
	pullRequestBranch = "fix/login"
	trackingRef       = "refs/remotes/origin/" + pullRequestBranch
)

// pullRequestFixture is a repository whose pull request branch is on origin and
// also exists locally, at the same commit.
func pullRequestFixture(t *testing.T) string {
	t.Helper()
	repo := initTestRepo(t)
	for _, args := range [][]string{
		{"checkout", "-q", "-b", pullRequestBranch},
		{"commit", "-q", "--allow-empty", "-m", "pushed"},
		{"push", "-q", "origin", pullRequestBranch},
		{"fetch", "-q", "origin"},
		{"checkout", "-q", "main"},
	} {
		gitOutput(t, repo, args...)
	}
	return repo
}

// openPullRequest creates a worktree from the branch and returns its head and
// the setup output.
func openPullRequest(t *testing.T, repo string) (head, output string) {
	t.Helper()
	var progress bytes.Buffer
	result, err := NewManager(zerolog.Nop()).CreateFromExistingBranch(context.Background(), CreateFromExistingBranchOpts{
		RepoPath:          repo,
		WorktreeBaseDir:   filepath.Join(t.TempDir(), "worktrees"),
		RepoName:          "my-repo",
		BranchName:        pullRequestBranch,
		SetupScriptOutput: &progress,
	})
	if err != nil {
		t.Fatalf("CreateFromExistingBranch: %v", err)
	}
	if current := gitOutput(t, result.WorktreePath, "branch", "--show-current"); current != pullRequestBranch {
		t.Fatalf("worktree is on %q, want %q", current, pullRequestBranch)
	}
	return gitOutput(t, result.WorktreePath, "rev-parse", "HEAD"), progress.String()
}

// pushUnseen adds a commit to branch, force-pushes it as the pull request's
// branch, and leaves the remote-tracking ref where it was, as if the push came
// from another clone. A commit on main is dropped again afterwards.
func pushUnseen(t *testing.T, repo, branch string) {
	t.Helper()
	seen := gitOutput(t, repo, "rev-parse", trackingRef)
	gitOutput(t, repo, "checkout", "-q", branch)
	gitOutput(t, repo, "commit", "-q", "--allow-empty", "-m", "from another clone")
	gitOutput(t, repo, "push", "-q", "--force", "origin", "HEAD:refs/heads/"+pullRequestBranch)
	gitOutput(t, repo, "update-ref", trackingRef, seen)
	if branch == "main" {
		gitOutput(t, repo, "reset", "-q", "--hard", "HEAD~1")
	}
	gitOutput(t, repo, "checkout", "-q", "main")
}

func localBranches(t *testing.T, repo string) string {
	t.Helper()
	return gitOutput(t, repo, "for-each-ref", "--format=%(refname:short)", "refs/heads")
}

func TestOpeningAPullRequestKeepsUnpushedLocalCommits_Sessions_AC309301(t *testing.T) {
	repo := pullRequestFixture(t)
	gitOutput(t, repo, "checkout", "-q", pullRequestBranch)
	gitOutput(t, repo, "commit", "-q", "--allow-empty", "-m", "never pushed")
	unpushed := gitOutput(t, repo, "rev-parse", "HEAD")
	gitOutput(t, repo, "checkout", "-q", "main")

	head, output := openPullRequest(t, repo)

	if want := gitOutput(t, repo, "rev-parse", trackingRef); head != want {
		t.Fatalf("worktree head = %s, want the pull request's %s", head, want)
	}
	saved := gitOutput(t, repo, "for-each-ref", "--format=%(refname:short)", "--points-at="+unpushed, "refs/heads")
	if saved == "" {
		t.Fatal("no branch holds the unpushed commit")
	}
	if !strings.Contains(output, saved) {
		t.Fatalf("setup output %q does not name %q", output, saved)
	}
}

func TestOpeningAPullRequestAddsNoBranchWithoutUnpushedCommits_Sessions_AC309302(t *testing.T) {
	tests := map[string]func(t *testing.T, repo string){
		"local branch matches origin": func(*testing.T, string) {},
		"no local branch": func(t *testing.T, repo string) {
			gitOutput(t, repo, "branch", "-D", pullRequestBranch)
		},
		// The replaced commit was pushed once, so it is not unpushed work. A
		// fresh clone has no reflog for its remote-tracking refs.
		"origin was force-pushed since the last fetch": func(t *testing.T, repo string) {
			pushUnseen(t, repo, "main")
			gitOutput(t, repo, "reflog", "expire", "--expire=all", trackingRef)
		},
		"a fetch already brought in the force push": func(t *testing.T, repo string) {
			pushUnseen(t, repo, "main")
			gitOutput(t, repo, "fetch", "-q", "origin", "+refs/heads/"+pullRequestBranch+":"+trackingRef)
		},
		// Somebody else published it after this clone last fetched.
		"origin has the commit since the last fetch": func(t *testing.T, repo string) {
			pushUnseen(t, repo, pullRequestBranch)
		},
	}
	for name, arrange := range tests {
		t.Run(name, func(t *testing.T) {
			repo := pullRequestFixture(t)
			arrange(t, repo)

			_, output := openPullRequest(t, repo)

			if got := localBranches(t, repo); got != pullRequestBranch+"\nmain" {
				t.Fatalf("local branches = %q, want only main and the pull request's", got)
			}
			if output != "" {
				t.Fatalf("setup output = %q, want none", output)
			}
		})
	}
}
