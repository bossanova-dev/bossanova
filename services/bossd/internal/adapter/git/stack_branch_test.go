package git

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"
)

// stackFixture is one clone with a session worktree for "lower", two commits
// over main, and one for "upper", which carries copies of both plus its own
// commit on a branch aimed at main: what agents do by hand.
type stackFixture struct {
	repo, lower, upper string
	m                  *Manager
}

func newStackFixture(t *testing.T) stackFixture {
	t.Helper()
	repo := initTestRepo(t)
	f := stackFixture{repo: repo, lower: filepath.Join(t.TempDir(), "lower"), upper: filepath.Join(t.TempDir(), "upper"), m: NewManager(zerolog.Nop())}
	mustGit(t, repo, "worktree", "add", "-q", "-b", "lower", f.lower, "origin/main")
	commitFile(t, f.lower, "a.txt", "one\n")
	commitFile(t, f.lower, "b.txt", "two\n")
	mustGit(t, f.lower, "push", "-q", "origin", "lower")
	mustGit(t, repo, "worktree", "add", "-q", "-b", "upper", f.upper, "origin/main")
	// A commit under the copies, so they get new SHAs.
	commitFile(t, repo, "main.txt", "main\n")
	mustGit(t, repo, "push", "-q", "origin", "main")
	mustGit(t, f.upper, "reset", "-q", "--hard", "origin/main")
	mustGit(t, f.upper, "cherry-pick", "lower~2..lower")
	commitFile(t, f.upper, "own.txt", "own\n")
	mustGit(t, f.upper, "push", "-q", "origin", "upper")
	return f
}

// assertOwn checks that upper adds exactly its own commit to origin/<base>, is
// pushed, and is recorded as starting at that base.
func (f stackFixture) assertOwn(t *testing.T, base string) {
	t.Helper()
	mustGit(t, f.upper, "fetch", "-q", "origin")
	if got := mustGit(t, f.upper, "diff", "--name-only", "origin/"+base, "HEAD"); got != "own.txt" {
		t.Errorf("upper changes %q over %s; want own.txt", got, base)
	}
	if n := mustGit(t, f.upper, "rev-list", "--count", "origin/"+base+"..HEAD"); n != "1" {
		t.Errorf("upper has %s commits over %s; want 1", n, base)
	}
	if mustGit(t, f.upper, "rev-parse", "HEAD") != mustGit(t, f.upper, "rev-parse", "origin/upper") {
		t.Error("upper was not pushed")
	}
	starts, err := f.m.StackStarts(t.Context(), f.repo)
	if start := starts["upper"]; err != nil || start != mustGit(t, f.upper, "rev-parse", "origin/"+base) {
		t.Errorf("recorded start = %q, %v; want the tip of %s", start, err, base)
	}
}

func (f stackFixture) move(t *testing.T, from, onto string) *RebaseResult {
	t.Helper()
	res, err := f.m.MoveBranch(t.Context(), f.upper, "upper", from, onto)
	if err != nil {
		t.Fatalf("move upper from %s to %s: %v", from, onto, err)
	}
	return res
}

// Stacking a branch leaves the copies it carried behind, and it then follows
// the branch below through an amended commit and a squash merge, neither of
// which leaves a commit git could recognise.
func TestMoveBranchFollowsTheBranchBelow(t *testing.T) {
	f := newStackFixture(t)
	if f.move(t, "main", "lower").IsSameChange {
		t.Error("leaving copied commits behind was called the same change")
	}
	f.assertOwn(t, "lower")

	writeFile(t, f.lower, "b.txt", "two, amended\n")
	mustGit(t, f.lower, "commit", "-q", "-a", "--amend", "-m", "b amended")
	mustGit(t, f.lower, "push", "-q", "--force", "origin", "lower")
	if !f.move(t, "lower", "lower").IsSameChange {
		t.Error("the same change on an amended base was called another one")
	}
	f.assertOwn(t, "lower")

	mustGit(t, f.repo, "merge", "-q", "--squash", "lower")
	mustGit(t, f.repo, "commit", "-q", "-m", "squashed")
	mustGit(t, f.repo, "push", "-q", "origin", "main")
	f.move(t, "lower", "main")
	f.assertOwn(t, "main")

	head := mustGit(t, f.upper, "rev-parse", "HEAD")
	f.move(t, "main", "main")
	if got := mustGit(t, f.upper, "rev-parse", "HEAD"); got != head {
		t.Error("a branch already in place was rewritten")
	}
}

// GitHub rewrites the branches above a merged one itself. The worktree takes
// that rewrite, even when an agent's own fetch already updated the tracking
// ref, and keeps nothing of the old history.
func TestMoveBranchFollowsARemoteRewrite(t *testing.T) {
	f := newStackFixture(t)
	f.move(t, "main", "lower")
	old := mustGit(t, f.upper, "rev-parse", "HEAD")

	mustGit(t, f.repo, "merge", "-q", "--squash", "lower")
	mustGit(t, f.repo, "commit", "-q", "-m", "squashed")
	mustGit(t, f.repo, "push", "-q", "origin", "main")
	mustGit(t, f.repo, "checkout", "-q", "--detach", "origin/main")
	mustGit(t, f.repo, "cherry-pick", old)
	mustGit(t, f.repo, "push", "-q", "--force", "origin", "HEAD:refs/heads/upper")

	if res := f.move(t, "lower", "main"); !res.IsSameChange || res.PriorHead != old {
		t.Errorf("result = %+v; want the same change as %s", res, old)
	}
	f.assertOwn(t, "main")
	if mustGit(t, f.upper, "rev-parse", "HEAD") != mustGit(t, f.repo, "rev-parse", "HEAD") {
		t.Error("upper is not the rewritten branch")
	}
}

// Taken off again while main stood still, a branch contains main already, and
// still has to leave the commits of the branch below behind.
func TestMoveBranchOffAgain(t *testing.T) {
	f := newStackFixture(t)
	mustGit(t, f.lower, "rebase", "-q", "origin/main")
	mustGit(t, f.lower, "push", "-q", "--force", "origin", "lower")
	f.move(t, "main", "lower")
	f.move(t, "lower", "main")
	f.assertOwn(t, "main")
}

// A session that has opened no pull request yet moves locally only.
func TestMoveBranchBeforeTheFirstPush(t *testing.T) {
	f := newStackFixture(t)
	mustGit(t, f.repo, "push", "-q", "origin", ":upper")
	f.move(t, "main", "lower")
	if got := mustGit(t, f.upper, "diff", "--name-only", "origin/lower", "HEAD"); got != "own.txt" {
		t.Errorf("upper changes %q over lower; want own.txt", got)
	}
	if got := mustGit(t, f.upper, "ls-remote", "origin", "refs/heads/upper"); got != "" {
		t.Errorf("pushed %q; want nothing", got)
	}
}

// Whatever stops a move, the branch, its files and its record stay as they
// were.
func TestMoveBranchLeavesTheBranchAlone(t *testing.T) {
	for name, tc := range map[string]struct {
		spoil func(t *testing.T, f stackFixture)
		want  error
	}{
		"conflict": {func(t *testing.T, f stackFixture) {
			writeFile(t, f.lower, "own.txt", "another\n")
			mustGit(t, f.lower, "add", ".")
			mustGit(t, f.lower, "commit", "-q", "-m", "clash")
			mustGit(t, f.lower, "push", "-q", "origin", "lower")
		}, ErrRebaseConflict},
		"unpushed commit after a remote rewrite": {func(t *testing.T, f stackFixture) {
			mustGit(t, f.repo, "push", "-q", "--force", "origin", "main:refs/heads/upper")
			commitFile(t, f.upper, "unpushed.txt", "x\n")
		}, ErrBranchNotPushed},
		"uncommitted work": {func(t *testing.T, f stackFixture) {
			writeFile(t, f.upper, "own.txt", "half done\n")
		}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := newStackFixture(t)
			tc.spoil(t, f)
			head := mustGit(t, f.upper, "rev-parse", "HEAD")
			status := mustGit(t, f.upper, "status", "--porcelain")
			_, err := f.m.MoveBranch(context.Background(), f.upper, "upper", "main", "lower")
			if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Fatalf("err = %v; want %v", err, tc.want)
			}
			if got := mustGit(t, f.upper, "rev-parse", "HEAD"); got != head {
				t.Errorf("HEAD moved from %s to %s", head, got)
			}
			if got := mustGit(t, f.upper, "status", "--porcelain"); got != status {
				t.Errorf("status = %q; want %q", got, status)
			}
			if got := mustGit(t, f.upper, "branch", "--show-current"); got != "upper" {
				t.Errorf("on %q; want upper", got)
			}
			if starts, err := f.m.StackStarts(t.Context(), f.repo); err != nil || len(starts) != 0 {
				t.Errorf("recorded starts %v, %v; want none", starts, err)
			}
		})
	}
}
