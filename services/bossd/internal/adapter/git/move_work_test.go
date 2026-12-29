package git

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"
)

// otherComputer clones the fixture's origin, as a second computer would have it.
func otherComputer(t *testing.T, repo string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "clone")
	mustGit(t, t.TempDir(), "clone", "-q", mustGit(t, repo, "remote", "get-url", "origin"), dir)
	mustGit(t, dir, "config", "user.name", "Test")
	mustGit(t, dir, "config", "user.email", "test@example.com")
	return dir
}

// arrive unpacks work in the clone at repo and returns its worktree.
func arrive(t *testing.T, m *Manager, repo, bundle string, work domain.PackedWork) string {
	t.Helper()
	if err := m.UnpackWork(t.Context(), repo, "main", "work", "s1", bundle, work); err != nil {
		t.Fatal(err)
	}
	worktree := filepath.Join(t.TempDir(), "wt")
	if _, err := m.Resurrect(t.Context(), ResurrectOpts{
		RepoPath: repo, WorktreePath: worktree, BranchName: "work", BaseBranch: "main", Uncommitted: work.Uncommitted,
	}); err != nil {
		t.Fatal(err)
	}
	return worktree
}

func readFixture(t *testing.T, dir, name string) string {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

func TestMoveWorkThereAndBack_Sessions_AC561001(t *testing.T) {
	q := unsavedFixture(t)
	q.DefaultBranch = "main"
	here := NewManager(zerolog.Nop())
	bundle := filepath.Join(t.TempDir(), "work.bundle")

	commitFile(t, q.WorktreePath, "committed.txt", "not pushed\n")
	writeFixture(t, q.WorktreePath, "tracked.txt", "changed\n")
	writeFixture(t, q.WorktreePath, "new/file.txt", "new\n")
	writeFixture(t, q.WorktreePath, ".claude/scratch/notes.md", "notes\n")
	mustGit(t, q.WorktreePath, "add", "tracked.txt")
	before := mustGit(t, q.WorktreePath, "status", "--porcelain")

	work, err := here.PackWork(t.Context(), q, "s1", bundle)
	if err != nil {
		t.Fatal(err)
	}
	if after := mustGit(t, q.WorktreePath, "status", "--porcelain"); after != before {
		t.Errorf("packing changed the worktree: %q, was %q", after, before)
	}

	there := otherComputer(t, q.RepoPath)
	worktree := arrive(t, here, there, bundle, work)
	for name, want := range map[string]string{
		"committed.txt": "not pushed\n", "tracked.txt": "changed\n", "new/file.txt": "new\n", ".claude/scratch/notes.md": "notes\n",
	} {
		if got := readFixture(t, worktree, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if head := mustGit(t, worktree, "rev-parse", "HEAD"); head != mustGit(t, q.WorktreePath, "rev-parse", "HEAD") {
		t.Errorf("the branch is at %s there", head)
	}
	// trimmed by mustGit, so the first entry has no leading space.
	if got := mustGit(t, worktree, "status", "--porcelain", "-uall"); got != "M tracked.txt\n?? new/file.txt" {
		t.Errorf("status there = %q", got)
	}

	// It is rewritten there and comes back, over the branch left behind here.
	mustGit(t, worktree, "add", "--all")
	mustGit(t, worktree, "commit", "-q", "--amend", "-m", "all of it")
	back := q
	back.RepoPath, back.WorktreePath = there, worktree
	work, err = here.PackWork(t.Context(), back, "s1", bundle)
	if err != nil {
		t.Fatal(err)
	}
	mustGit(t, q.RepoPath, "worktree", "remove", "--force", q.WorktreePath)
	home := arrive(t, here, q.RepoPath, bundle, work)
	if got := readFixture(t, home, ".claude/scratch/notes.md"); got != "notes\n" {
		t.Errorf("notes back home = %q", got)
	}
	if got := mustGit(t, home, "log", "-1", "--format=%s"); got != "all of it" {
		t.Errorf("last commit back home = %q", got)
	}
}

func TestUnpackWorkKeepsAnotherBranchOfThatName_Sessions_AC561003(t *testing.T) {
	q := unsavedFixture(t)
	q.DefaultBranch = "main"
	m := NewManager(zerolog.Nop())
	bundle := filepath.Join(t.TempDir(), "work.bundle")
	commitFile(t, q.WorktreePath, "mine.txt", "mine\n")
	work, err := m.PackWork(t.Context(), q, "s1", bundle)
	if err != nil {
		t.Fatal(err)
	}
	there := otherComputer(t, q.RepoPath)
	mustGit(t, there, "checkout", "-q", "-b", "work")
	mustGit(t, there, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "theirs")
	theirs := mustGit(t, there, "rev-parse", "work")
	mustGit(t, there, "checkout", "-q", "main")
	var refused *domain.CannotMoveError
	if err := m.UnpackWork(t.Context(), there, "main", "work", "s1", bundle, work); !errors.As(err, &refused) {
		t.Errorf("unpack over other work = %v", err)
	}
	if got := mustGit(t, there, "rev-parse", "work"); got != theirs {
		t.Error("the other branch was overwritten")
	}
}

func TestPackWorkRefusesWhatItCannotCarry_Sessions_AC561003(t *testing.T) {
	for name, arrange := range map[string]func(*testing.T, domain.UnsavedWorkQuery){
		"a nested repository": func(t *testing.T, q domain.UnsavedWorkQuery) {
			dir := filepath.Join(q.WorktreePath, "nested")
			mustGit(t, q.WorktreePath, "init", "-q", dir)
			mustGit(t, dir, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "x")
		},
		"an ignored nested repository": func(t *testing.T, q domain.UnsavedWorkQuery) {
			mustGit(t, q.WorktreePath, "init", "-q", filepath.Join(q.WorktreePath, ".claude/scratch/nested"))
		},
		"a rebase under way": func(t *testing.T, q domain.UnsavedWorkQuery) {
			dir := mustGit(t, q.WorktreePath, "rev-parse", "--absolute-git-dir")
			if err := os.Mkdir(filepath.Join(dir, "rebase-merge"), 0o700); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			q := unsavedFixture(t)
			q.DefaultBranch = "main"
			arrange(t, q)
			var refused *domain.CannotMoveError
			if _, err := NewManager(zerolog.Nop()).PackWork(t.Context(), q, "s1", filepath.Join(t.TempDir(), "b")); !errors.As(err, &refused) {
				t.Errorf("pack = %v", err)
			}
		})
	}
}
