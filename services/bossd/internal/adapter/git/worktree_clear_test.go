package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"
)

// clearWorld is a repository and a create that refuses to clear any directory
// it is asked about.
type clearWorld struct {
	repo  string
	opts  CreateOpts
	path  string
	asked int
}

func newClearWorld(t *testing.T) *clearWorld {
	t.Helper()
	// git reports worktree paths with symlinks resolved.
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := &clearWorld{repo: initTestRepo(t)}
	w.opts = CreateOpts{
		RepoPath: w.repo, BaseBranch: "main", RepoName: "my-repo", BranchName: "topic",
		WorktreeBaseDir: base,
		MayClear: func(context.Context, string) error {
			w.asked++
			return ErrWorktreeHoldsWork
		},
	}
	w.path = filepath.Join(base, "my-repo", "topic")
	return w
}

// leftover puts at the path what a removal can leave behind: a file and a
// build tool's link.
func (w *clearWorld) leftover(t *testing.T) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(w.path, "services"), 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, w.path, "services/mine", "work\n")
	if err := os.Symlink(t.TempDir(), filepath.Join(w.path, "bazel-out")); err != nil {
		t.Fatal(err)
	}
}

func (w *clearWorld) create() (*CreateResult, error) {
	return NewManager(zerolog.Nop()).Create(context.Background(), w.opts)
}

func expectFile(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("file is gone: %v", err)
	}
}

func TestCreateMovesAsideADirectoryGitDoesNotKnow_Sessions_AC309106(t *testing.T) {
	for name, gitFile := range map[string]string{
		"with no .git":                         "",
		"with a .git naming a missing git dir": "gitdir: /nonexistent/worktrees/gone\n",
	} {
		t.Run(name, func(t *testing.T) {
			w := newClearWorld(t)
			w.leftover(t)
			if gitFile != "" {
				writeFile(t, w.path, ".git", gitFile)
			}

			result, err := w.create()

			if err != nil || result.WorktreePath != w.path || w.asked != 0 {
				t.Fatalf("Create = %+v, %v (asked %d times)", result, err, w.asked)
			}
			expectFile(t, filepath.Join(w.path+"~leftover", "services", "mine"))
			if _, err := os.Lstat(filepath.Join(w.path+"~leftover", "bazel-out")); err != nil {
				t.Fatalf("link is gone: %v", err)
			}
		})
	}

	t.Run("from an existing branch", func(t *testing.T) {
		w := newClearWorld(t)
		w.leftover(t)
		mustGit(t, w.repo, "push", "origin", "main:topic")

		_, err := NewManager(zerolog.Nop()).CreateFromExistingBranch(context.Background(), CreateFromExistingBranchOpts{
			RepoPath: w.repo, RepoName: w.opts.RepoName, WorktreeBaseDir: w.opts.WorktreeBaseDir,
			BranchName: "topic", MayClear: w.opts.MayClear,
		})

		if err != nil {
			t.Fatalf("CreateFromExistingBranch: %v", err)
		}
		expectFile(t, filepath.Join(w.path+"~leftover", "services", "mine"))
	})

	t.Run("beside an earlier one", func(t *testing.T) {
		w := newClearWorld(t)
		w.leftover(t)
		if err := os.Mkdir(w.path+"~leftover", 0o750); err != nil {
			t.Fatal(err)
		}

		if _, err := w.create(); err != nil {
			t.Fatalf("Create: %v", err)
		}
		expectFile(t, filepath.Join(w.path+"~leftover-2", "services", "mine"))
	})
}

func TestCreateRefusesWhatItCannotMoveAside_Sessions_AC309106(t *testing.T) {
	t.Run("a .git it cannot judge", func(t *testing.T) {
		w := newClearWorld(t)
		w.leftover(t)
		writeFile(t, w.path, ".git", "gitdir: "+t.TempDir()+"\n")

		_, err := w.create()

		if !errors.Is(err, ErrWorktreeHoldsWork) || w.asked != 1 {
			t.Fatalf("Create = %v (asked %d times), want the check's refusal", err, w.asked)
		}
		expectFile(t, filepath.Join(w.path, "services", "mine"))
	})

	t.Run("no free name", func(t *testing.T) {
		w := newClearWorld(t)
		w.leftover(t)
		if err := os.Mkdir(w.path+"~leftover", 0o750); err != nil {
			t.Fatal(err)
		}
		for n := 2; n <= 100; n++ {
			if err := os.Mkdir(fmt.Sprintf("%s~leftover-%d", w.path, n), 0o750); err != nil {
				t.Fatal(err)
			}
		}

		_, err := w.create()

		if !errors.Is(err, ErrWorktreeHoldsWork) {
			t.Fatalf("Create = %v, want a refusal", err)
		}
		expectFile(t, filepath.Join(w.path, "services", "mine"))
	})

	t.Run("a directory above a live worktree", func(t *testing.T) {
		w := newClearWorld(t)
		live := filepath.Join(w.path, "inner")
		mustGit(t, w.repo, "worktree", "add", "-b", "elsewhere", live)

		_, err := w.create()

		if !errors.Is(err, ErrWorktreeHoldsWork) || w.asked != 1 {
			t.Fatalf("Create = %v (asked %d times), want the check's refusal", err, w.asked)
		}
		expectFile(t, filepath.Join(live, ".git"))
	})
}
