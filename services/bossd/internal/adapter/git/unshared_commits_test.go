package git

import (
	"context"
	"testing"

	"github.com/rs/zerolog"
)

// unsharedFixture is a pushed repository with a local branch "work".
func unsharedFixture(t *testing.T) string {
	t.Helper()
	query := unsavedFixture(t)
	// The linked worktree would block the checkouts below.
	mustGit(t, query.RepoPath, "worktree", "remove", "--force", query.WorktreePath)
	return query.RepoPath
}

func TestBranchHoldsUnsharedCommits_Sessions_AC309113(t *testing.T) {
	commit := func(t *testing.T, repo string) string {
		t.Helper()
		mustGit(t, repo, "checkout", "-q", "work")
		mustGit(t, repo, "commit", "-q", "--allow-empty", "-m", "work")
		tip := mustGit(t, repo, "rev-parse", "HEAD")
		mustGit(t, repo, "checkout", "-q", "main")
		return tip
	}
	tests := []struct {
		name    string
		arrange func(t *testing.T, repo string) (published []string)
		want    bool
	}{
		{"nothing of its own", func(*testing.T, string) []string { return nil }, false},
		{"only this branch has the commit", func(t *testing.T, repo string) []string {
			commit(t, repo)
			return nil
		}, true},
		{"a nested branch name is not this branch", func(t *testing.T, repo string) []string {
			mustGit(t, repo, "branch", "-D", "work")
			mustGit(t, repo, "branch", "work/child")
			return nil
		}, false},
		{"another local branch has it", func(t *testing.T, repo string) []string {
			commit(t, repo)
			mustGit(t, repo, "branch", "copy", "work")
			return nil
		}, false},
		{"a tag has it", func(t *testing.T, repo string) []string {
			commit(t, repo)
			mustGit(t, repo, "tag", "kept", "work")
			return nil
		}, false},
		{"the remote has it", func(t *testing.T, repo string) []string {
			commit(t, repo)
			mustGit(t, repo, "push", "-q", "origin", "work")
			return nil
		}, false},
		{"a published commit has it", func(t *testing.T, repo string) []string {
			return []string{commit(t, repo)}
		}, false},
		{"a published commit this clone lacks", func(t *testing.T, repo string) []string {
			commit(t, repo)
			return []string{"0000000000000000000000000000000000000000"}
		}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo := unsharedFixture(t)
			published := tc.arrange(t, repo)

			got, err := NewManager(zerolog.Nop()).BranchHoldsUnsharedCommits(context.Background(), repo, "work", published)
			if err != nil || got != tc.want {
				t.Fatalf("BranchHoldsUnsharedCommits = %v, %v, want %v", got, err, tc.want)
			}
		})
	}
}

func TestBranchHoldsUnsharedCommitsReportsAnUnreadableRepository_Sessions_AC309113(t *testing.T) {
	_, err := NewManager(zerolog.Nop()).BranchHoldsUnsharedCommits(context.Background(), t.TempDir(), "work", nil)
	if err == nil {
		t.Fatal("err = nil, want the branch kept because nothing could be checked")
	}
}
