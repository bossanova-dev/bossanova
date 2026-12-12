package repomove

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	base := []string{"-C", dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main", "-c", "worktree.useRelativePaths=false"}
	cmd := exec.Command("git", append(base, args...)...)
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
}

// tempBase is a real (symlink-free) temp directory, so expected paths compare
// textually with the ones git writes.
func tempBase(t *testing.T) string {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return base
}

// newRepoWithWorktree creates <base>/old with one commit and an origin, plus a
// linked worktree <base>/wt registered as "wt".
func newRepoWithWorktree(t *testing.T, base string) (repo, worktree string) {
	t.Helper()
	repo = filepath.Join(base, "old")
	if err := os.Mkdir(repo, 0o750); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "remote", "add", "origin", "git@github.com:acme/widget.git")
	runGit(t, repo, "commit", "-q", "--allow-empty", "-m", "fixture")
	worktree = filepath.Join(base, "wt")
	runGit(t, repo, "worktree", "add", "-q", "-b", "feature", worktree)
	return repo, worktree
}

func moveRepo(t *testing.T, from, to string) {
	t.Helper()
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
}

func moved(from, to string) Move {
	return Move{From: from, To: to, CommonDir: filepath.Join(to, ".git")}
}

func readGitFile(t *testing.T, worktree string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(worktree, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestInspect(t *testing.T) {
	t.Parallel()
	base := tempBase(t)
	repo, worktree := newRepoWithWorktree(t, base)
	sub := filepath.Join(repo, "sub")
	if err := os.Mkdir(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(base, "plain")
	if err := os.Mkdir(plain, 0o750); err != nil {
		t.Fatal(err)
	}

	got, err := Inspect(context.Background(), repo)
	if err != nil {
		t.Fatalf("Inspect(main checkout) = %v", err)
	}
	if want := filepath.Join(repo, ".git"); got.CommonDir != want || got.OriginURL != "git@github.com:acme/widget.git" {
		t.Fatalf("Inspect = %+v, want common dir %s and the origin remote", got, want)
	}

	for _, tc := range []struct {
		name string
		path string
		want error
	}{
		{"subdirectory", sub, ErrNotTopLevel},
		{"linked worktree", worktree, ErrLinkedWorktree},
		{"plain directory", plain, ErrNotCheckout},
	} {
		if _, err := Inspect(context.Background(), tc.path); !errors.Is(err, tc.want) {
			t.Errorf("Inspect(%s) = %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestInspectNamesCommonDirThroughGivenPath(t *testing.T) {
	t.Parallel()
	base := tempBase(t)
	repo, _ := newRepoWithWorktree(t, base)
	link := filepath.Join(base, "link")
	if err := os.Symlink(repo, link); err != nil {
		t.Fatal(err)
	}
	got, err := Inspect(context.Background(), link)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(link, ".git"); got.CommonDir != want {
		t.Fatalf("CommonDir = %s, want %s", got.CommonDir, want)
	}
}

func TestSameOrigin(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		stored, remote string
		want           bool
	}{
		{"https://github.com/acme/widget.git", "git@github.com:acme/widget.git", true},
		{"https://github.com/acme/widget", "https://bob:s3cret@github.com/acme/widget.git", true},
		{"https://github.com/acme/widget.git", "git@github.com:acme/other.git", false},
		{"/srv/mirror/widget.git", "/srv/mirror/widget.git", true},
		{"/srv/mirror/widget.git", "/srv/mirror/other.git", false},
		{"https://github.com/acme/widget.git", "/srv/mirror/widget.git", false},
		{"", "", true},
		{"", "git@github.com:acme/widget.git", false},
		{"https://github.com/acme/widget.git", "", false},
	} {
		if got := SameOrigin(tc.stored, tc.remote); got != tc.want {
			t.Errorf("SameOrigin(%q, %q) = %v, want %v", tc.stored, tc.remote, got, tc.want)
		}
	}
}

func TestRepairWorktreeLinks(t *testing.T) {
	t.Parallel()

	t.Run("old path still a symlink to the new one", func(t *testing.T) {
		t.Parallel()
		base := tempBase(t)
		oldPath, worktree := newRepoWithWorktree(t, base)
		newPath := filepath.Join(base, "new")
		moveRepo(t, oldPath, newPath)
		if err := os.Symlink(newPath, oldPath); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(readGitFile(t, worktree), oldPath) {
			t.Fatalf("fixture .git does not go through the old path: %q", readGitFile(t, worktree))
		}

		report := RepairWorktreeLinks(moved(oldPath, newPath))
		if len(report.Failures) != 0 || len(report.Repaired) != 1 || report.Repaired[0] != worktree {
			t.Fatalf("report = %+v, want %s repaired", report, worktree)
		}
		if got, want := readGitFile(t, worktree), "gitdir: "+filepath.Join(newPath, ".git", "worktrees", "wt")+"\n"; got != want {
			t.Fatalf(".git = %q, want %q", got, want)
		}
		if err := os.Remove(oldPath); err != nil {
			t.Fatal(err)
		}
		runGit(t, worktree, "status", "--short")

		if again := RepairWorktreeLinks(moved(oldPath, newPath)); len(again.Repaired)+len(again.Failures) != 0 {
			t.Fatalf("second repair = %+v, want nothing to do", again)
		}
	})

	t.Run("old path gone", func(t *testing.T) {
		t.Parallel()
		base := tempBase(t)
		oldPath, worktree := newRepoWithWorktree(t, base)
		newPath := filepath.Join(base, "new")
		moveRepo(t, oldPath, newPath)

		report := RepairWorktreeLinks(moved(oldPath, newPath))
		if len(report.Failures) != 0 || len(report.Repaired) != 1 {
			t.Fatalf("report = %+v, want one repair", report)
		}
		runGit(t, worktree, "status", "--short")
	})

	t.Run("unmoved checkout needs nothing", func(t *testing.T) {
		t.Parallel()
		base := tempBase(t)
		repo, worktree := newRepoWithWorktree(t, base)
		before := readGitFile(t, worktree)
		if report := RepairWorktreeLinks(moved(repo, repo)); len(report.Repaired)+len(report.Failures) != 0 {
			t.Fatalf("report = %+v, want nothing to do", report)
		}
		if readGitFile(t, worktree) != before {
			t.Fatal(".git file changed")
		}
	})

	t.Run("missing worktree is skipped", func(t *testing.T) {
		t.Parallel()
		base := tempBase(t)
		oldPath, worktree := newRepoWithWorktree(t, base)
		if err := os.RemoveAll(worktree); err != nil {
			t.Fatal(err)
		}
		newPath := filepath.Join(base, "new")
		moveRepo(t, oldPath, newPath)
		if report := RepairWorktreeLinks(moved(oldPath, newPath)); len(report.Repaired)+len(report.Failures) != 0 {
			t.Fatalf("report = %+v, want the missing worktree skipped", report)
		}
	})

	t.Run("unreadable registration is a failure", func(t *testing.T) {
		t.Parallel()
		base := tempBase(t)
		repo, _ := newRepoWithWorktree(t, base)
		admin := filepath.Join(repo, ".git", "worktrees", "wt")
		if err := os.Remove(filepath.Join(admin, "gitdir")); err != nil {
			t.Fatal(err)
		}
		report := RepairWorktreeLinks(moved(repo, repo))
		if len(report.Failures) != 1 || report.Failures[0].WorktreePath != admin || len(report.Repaired) != 0 {
			t.Fatalf("report = %+v, want one failure naming %s", report, admin)
		}
	})
}

// addNestedWorktree adds a linked worktree inside repo, where Claude Code
// keeps its own worktrees, so it moves with the checkout.
func addNestedWorktree(t *testing.T, repo string) {
	t.Helper()
	runGit(t, repo, "worktree", "add", "-q", "-b", "nested", filepath.Join(repo, ".claude", "worktrees", "x"))
}

func TestRepairWorktreeLinksNestedWorktree(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		symlink bool
	}{
		{"old path still a symlink to the new one", true},
		{"old path gone", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			base := tempBase(t)
			oldPath, worktree := newRepoWithWorktree(t, base)
			addNestedWorktree(t, oldPath)
			newPath := filepath.Join(base, "new")
			moveRepo(t, oldPath, newPath)
			if tc.symlink {
				if err := os.Symlink(newPath, oldPath); err != nil {
					t.Fatal(err)
				}
			}
			nested := filepath.Join(newPath, ".claude", "worktrees", "x")

			report := RepairWorktreeLinks(moved(oldPath, newPath))
			slices.Sort(report.Repaired)
			if want := []string{nested, worktree}; len(report.Failures) != 0 || !slices.Equal(report.Repaired, want) {
				t.Fatalf("report = %+v, want %v repaired", report, want)
			}
			if tc.symlink {
				if err := os.Remove(oldPath); err != nil {
					t.Fatal(err)
				}
			}
			runGit(t, newPath, "worktree", "prune")
			runGit(t, nested, "status", "--short")
			runGit(t, worktree, "status", "--short")

			if again := RepairWorktreeLinks(moved(newPath, newPath)); len(again.Repaired)+len(again.Failures) != 0 {
				t.Fatalf("re-run = %+v, want nothing to do", again)
			}
		})
	}
}

// git records a new worktree under the real path of its location, resolving
// only the symlinks that existed then. Moving a checkout and leaving a symlink
// at a parent of the old path (Documents/Code -> Code) makes every fully
// resolved spelling of the old path go through the new symlink instead.
func TestRepairWorktreeLinksNestedWorktreeUnderSymlinkedAncestor(t *testing.T) {
	t.Parallel()
	base := tempBase(t)
	realHome := filepath.Join(base, "real")
	home := filepath.Join(base, "home")
	if err := os.MkdirAll(filepath.Join(realHome, "Documents", "Code"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(realHome, "Code"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realHome, home); err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join(home, "Documents", "Code", "widget")
	if err := os.Mkdir(oldPath, 0o750); err != nil {
		t.Fatal(err)
	}
	runGit(t, oldPath, "init", "-q")
	runGit(t, oldPath, "commit", "-q", "--allow-empty", "-m", "fixture")
	runGit(t, oldPath, "worktree", "add", "-q", "-b", "x", filepath.Join(oldPath, ".claude", "worktrees", "agent-x"))
	record := filepath.Join(oldPath, ".git", "worktrees", "agent-x", "gitdir")
	if b, err := os.ReadFile(record); err != nil || !strings.HasPrefix(string(b), filepath.Join(realHome, "Documents", "Code", "widget")) {
		t.Fatalf("fixture record = %q (err %v), want it under the resolved home", b, err)
	}

	newPath := filepath.Join(home, "Code", "widget")
	moveRepo(t, oldPath, newPath)
	oldParent := filepath.Join(home, "Documents", "Code")
	if err := os.Remove(oldParent); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "Code"), oldParent); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(newPath, ".claude", "worktrees", "agent-x")

	report := RepairWorktreeLinks(moved(oldPath, newPath))
	if len(report.Failures) != 0 || !slices.Equal(report.Repaired, []string{nested}) {
		t.Fatalf("report = %+v, want %s repaired", report, nested)
	}
	if err := os.Remove(oldParent); err != nil {
		t.Fatal(err)
	}
	runGit(t, newPath, "worktree", "prune")
	runGit(t, nested, "status", "--short")
}

func TestUnregisteredWorktrees(t *testing.T) {
	t.Parallel()
	base := tempBase(t)
	oldPath, worktree := newRepoWithWorktree(t, base)
	addNestedWorktree(t, oldPath)
	newPath := filepath.Join(base, "new")
	moveRepo(t, oldPath, newPath)
	if err := os.Symlink(newPath, oldPath); err != nil {
		t.Fatal(err)
	}
	clone := filepath.Join(base, "clone")
	if err := os.Mkdir(clone, 0o750); err != nil {
		t.Fatal(err)
	}
	runGit(t, clone, "init", "-q")
	runGit(t, clone, "remote", "add", "origin", "git@github.com:acme/widget.git")
	runGit(t, clone, "commit", "-q", "--allow-empty", "-m", "fixture")

	nestedViaOld := filepath.Join(oldPath, ".claude", "worktrees", "x")
	sessions := []string{worktree, nestedViaOld, filepath.Join(base, "gone")}

	if got := UnregisteredWorktrees(moved(oldPath, newPath), sessions); len(got) != 0 {
		t.Fatalf("moved checkout: unregistered = %v, want none", got)
	}
	if got, want := UnregisteredWorktrees(Move{From: oldPath, To: clone, CommonDir: filepath.Join(clone, ".git")}, sessions), []string{worktree, nestedViaOld}; !slices.Equal(got, want) {
		t.Fatalf("other clone: unregistered = %v, want %v", got, want)
	}
}
