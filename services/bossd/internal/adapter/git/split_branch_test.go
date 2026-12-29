package git

import (
	"errors"
	"testing"

	"github.com/recurser/bossd/internal/domain"
)

// Splitting ends a branch at its pushed commit and goes on in a new one, taking
// unfinished files along, and folding puts the new commits back on it.
func TestSplitAndFoldBranch_Sessions_AC559801(t *testing.T) {
	f := newStackFixture(t)
	next, err := f.m.SplitBranch(t.Context(), f.lower, "lower", "main", "lower-2")
	if err != nil || next != "lower-2" {
		t.Fatalf("split = %q, %v; want lower-2", next, err)
	}
	if got := mustGit(t, f.lower, "branch", "--show-current"); got != "lower-2" {
		t.Errorf("the worktree is on %s; want lower-2", got)
	}
	if starts, err := f.m.StackStarts(t.Context(), f.repo); err != nil || starts["lower-2"] != mustGit(t, f.repo, "rev-parse", "lower") {
		t.Errorf("recorded starts = %v, %v; want lower-2 at lower", starts, err)
	}

	writeFile(t, f.lower, "staged.txt", "unfinished\n")
	mustGit(t, f.lower, "add", "staged.txt")
	if err := f.m.EmptyCommit(t.Context(), f.lower, "start"); err != nil {
		t.Fatal(err)
	}
	if got := mustGit(t, f.lower, "diff", "--cached", "--name-only"); got != "staged.txt" {
		t.Errorf("the placeholder commit took the staged files with it; still staged: %q", got)
	}
	mustGit(t, f.lower, "commit", "-q", "-m", "next part")

	if err := f.m.FoldBranch(t.Context(), f.lower, "lower-2", "lower"); err != nil {
		t.Fatal(err)
	}
	mustGit(t, f.repo, "fetch", "-q", "origin")
	if mustGit(t, f.lower, "rev-parse", "HEAD") != mustGit(t, f.repo, "rev-parse", "origin/lower") {
		t.Error("the folded branch was not pushed")
	}
	if got := mustGit(t, f.repo, "for-each-ref", "refs/heads/lower-2", "refs/bossanova/stack/lower-2"); got != "" {
		t.Errorf("left behind: %s", got)
	}
}

func TestSplitBranchNeedsAPushedChange(t *testing.T) {
	f := newStackFixture(t)
	commitFile(t, f.lower, "c.txt", "three\n")
	if _, err := f.m.SplitBranch(t.Context(), f.lower, "lower", "main", "lower-2"); !errors.Is(err, ErrBranchNotPushed) {
		t.Errorf("unpushed: %v; want ErrBranchNotPushed", err)
	}
	mustGit(t, f.lower, "reset", "-q", "--hard", "origin/main")
	mustGit(t, f.lower, "push", "-q", "--force", "origin", "lower")
	if _, err := f.m.SplitBranch(t.Context(), f.lower, "lower", "main", "lower-2"); !errors.Is(err, domain.ErrNothingToSplit) {
		t.Errorf("no change: %v; want ErrNothingToSplit", err)
	}
}
