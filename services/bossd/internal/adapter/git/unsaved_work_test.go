package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/recurser/bossd/internal/domain"
)

// unsavedFixture is a pushed repository with one linked worktree on a branch.
func unsavedFixture(t *testing.T) domain.UnsavedWorkQuery {
	t.Helper()
	repo := initTestRepo(t)
	writeFixture(t, repo, ".gitignore", ".claude/scratch/\n.env\n*.out\n")
	writeFixture(t, repo, "tracked.txt", "one\n")
	mustGit(t, repo, "add", ".gitignore", "tracked.txt")
	mustGit(t, repo, "commit", "-m", "files")
	mustGit(t, repo, "push", "origin", "main")
	worktree := filepath.Join(t.TempDir(), "wt")
	mustGit(t, repo, "worktree", "add", "-b", "work", worktree)
	return domain.UnsavedWorkQuery{RepoPath: repo, WorktreePath: worktree, Branch: "work"}
}

func writeFixture(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// ignore makes git ignore patterns in the worktree without tracking a change.
func ignore(t *testing.T, q *domain.UnsavedWorkQuery, patterns string) {
	t.Helper()
	writeFixture(t, q.RepoPath, ".git/info/exclude", patterns+"\n")
}

func writeExecutable(t *testing.T, dir, name, content string) {
	t.Helper()
	writeFixture(t, dir, name, content)
	if err := os.Chmod(filepath.Join(dir, name), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestFindUnsavedWork_Sessions_AC306324(t *testing.T) {
	tests := []struct {
		name    string
		arrange func(t *testing.T, q *domain.UnsavedWorkQuery)
		want    domain.UnsavedKind
		// moved is the file git ignores that a move to another computer takes
		// along, although it never holds a removal.
		moved string
	}{
		{name: "clean", arrange: func(*testing.T, *domain.UnsavedWorkQuery) {}, want: domain.UnsavedNone},
		{name: "modified tracked file", arrange: func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeFixture(t, q.WorktreePath, "tracked.txt", "two\n")
		}, want: domain.UnsavedChanges},
		{name: "assume-unchanged file", arrange: func(t *testing.T, q *domain.UnsavedWorkQuery) {
			mustGit(t, q.WorktreePath, "update-index", "--assume-unchanged", "tracked.txt")
			writeFixture(t, q.WorktreePath, "tracked.txt", "two\n")
		}, want: domain.UnsavedChanges},
		{name: "untracked file", arrange: func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeFixture(t, q.WorktreePath, "notes.md", "mine\n")
		}, want: domain.UnsavedFiles},
		{name: "ignored notes folder", arrange: func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeFixture(t, q.WorktreePath, ".claude/scratch/day1.md", "days of work\n")
		}, want: domain.UnsavedNone, moved: ".claude/scratch/day1.md"},
		{name: "untracked file beside an ignored one", arrange: func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeFixture(t, q.WorktreePath, ".claude/scratch/day1.md", "scratch\n")
			writeFixture(t, q.WorktreePath, "notes.md", "mine\n")
		}, want: domain.UnsavedFiles, moved: ".claude/scratch/day1.md"},
		{name: "ignored node_modules", arrange: func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, "node_modules/")
			writeFixture(t, q.WorktreePath, "node_modules/pkg/index.js", "x\n")
			writeFixture(t, q.WorktreePath, "web/node_modules/pkg/index.js", "x\n")
		}, want: domain.UnsavedNone},
		{name: "new script in bin, not ignored", arrange: func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeFixture(t, q.WorktreePath, "bin/deploy.sh", "echo hours of work\n")
		}, want: domain.UnsavedFiles},
		{name: "new file in dist, not ignored", arrange: func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeFixture(t, q.WorktreePath, "dist/notes.md", "mine\n")
		}, want: domain.UnsavedFiles},
		{name: "new file in node_modules, not ignored", arrange: func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeFixture(t, q.WorktreePath, "node_modules/pkg/patch.js", "mine\n")
		}, want: domain.UnsavedFiles},
		{name: "ignored bin with a hand-written script", arrange: func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, "bin/")
			writeExecutable(t, q.WorktreePath, "bin/deploy.sh", "#!/bin/sh\necho mine\n")
		}, want: domain.UnsavedNone, moved: "bin/deploy.sh"},
		{name: "ignored bin with only built programs", arrange: func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, "bin/")
			writeExecutable(t, q.WorktreePath, "bin/linux", "\x7fELF\x02\x01\x01")
			writeExecutable(t, q.WorktreePath, "bin/darwin", "\xcf\xfa\xed\xfe\x0c\x00")
		}, want: domain.UnsavedNone},
		{name: "built program ignored by its own name", arrange: func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, "/bin/boss")
			writeExecutable(t, q.WorktreePath, "bin/boss", "\xcf\xfa\xed\xfe\x0c\x00")
		}, want: domain.UnsavedNone},
		{name: "built program in bin, not ignored", arrange: func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeExecutable(t, q.WorktreePath, "bin/tool", "\x7fELF\x02\x01\x01")
		}, want: domain.UnsavedFiles},
		{name: "ignored bin file with a binary header but not executable", arrange: func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, "bin/")
			writeFixture(t, q.WorktreePath, "bin/capture", "\x7fELF\x02\x01\x01")
		}, want: domain.UnsavedNone, moved: "bin/capture"},
		{name: "ignored dist", arrange: func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, "dist/")
			writeFixture(t, q.WorktreePath, "dist/app.js", "x\n")
		}, want: domain.UnsavedNone},
		{name: "copy of the main checkout's file", arrange: func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeFixture(t, q.RepoPath, ".env", "TOKEN=1\n")
			writeFixture(t, q.WorktreePath, ".env", "TOKEN=1\n")
		}, want: domain.UnsavedNone},
		{name: "edited copy of the main checkout's file", arrange: func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeFixture(t, q.RepoPath, ".env", "TOKEN=1\n")
			writeFixture(t, q.WorktreePath, ".env", "TOKEN=2\n")
		}, want: domain.UnsavedNone, moved: ".env"},
		{name: "symlink out of the worktree", arrange: func(t *testing.T, q *domain.UnsavedWorkQuery) {
			if err := os.Symlink(t.TempDir(), filepath.Join(q.WorktreePath, "bazel-out.out")); err != nil {
				t.Fatal(err)
			}
		}, want: domain.UnsavedNone},
		{name: "unpushed commit", arrange: func(t *testing.T, q *domain.UnsavedWorkQuery) {
			mustGit(t, q.WorktreePath, "commit", "--allow-empty", "-m", "local")
		}, want: domain.UnsavedCommits},
		{name: "commit on a deleted remote branch, known published", arrange: func(t *testing.T, q *domain.UnsavedWorkQuery) {
			mustGit(t, q.WorktreePath, "commit", "--allow-empty", "-m", "merged")
			q.PublishedSHAs = []string{mustGit(t, q.WorktreePath, "rev-parse", "HEAD")}
		}, want: domain.UnsavedNone},
		{name: "locked worktree", arrange: func(t *testing.T, q *domain.UnsavedWorkQuery) {
			mustGit(t, q.RepoPath, "worktree", "lock", q.WorktreePath)
		}, want: domain.UnsavedState},
		{name: "missing worktree", arrange: func(t *testing.T, q *domain.UnsavedWorkQuery) {
			q.WorktreePath = filepath.Join(t.TempDir(), "gone")
		}, want: domain.UnsavedNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := unsavedFixture(t)
			tt.arrange(t, &q)
			got, err := FindUnsavedWork(context.Background(), q)
			if err != nil {
				t.Fatalf("FindUnsavedWork: %v", err)
			}
			if got.Kind != tt.want {
				t.Fatalf("kind = %d (%q), want %d", got.Kind, got.Path, tt.want)
			}
			if _, err := os.Stat(q.WorktreePath); err != nil {
				return
			}
			moved, err := ignoredWork(context.Background(), q)
			if err != nil {
				t.Fatalf("ignoredWork: %v", err)
			}
			if strings.Join(moved, " ") != tt.moved {
				t.Fatalf("ignoredWork = %q, want %q", moved, tt.moved)
			}
		})
	}
}

// A worktree git cannot read is an unknown, never a clean one.
func TestFindUnsavedWorkReportsAnUnreadableWorktree_Sessions_AC306324(t *testing.T) {
	q := domain.UnsavedWorkQuery{WorktreePath: t.TempDir()}
	writeFixture(t, q.WorktreePath, "notes.md", "mine\n")
	if work, err := FindUnsavedWork(context.Background(), q); err == nil {
		t.Fatalf("FindUnsavedWork = %+v, want an error", work)
	}
}

// git answers about the enclosing repository for a plain directory inside one,
// and there an ignored folder reads as clean.
func TestFindUnsavedWorkJudgesOnlyAWorktreeRoot_Sessions_AC306324(t *testing.T) {
	q := unsavedFixture(t)
	ignore(t, &q, ".worktrees/\n*.out")
	live := filepath.Join(q.RepoPath, ".worktrees", "feature", "x")
	mustGit(t, q.RepoPath, "worktree", "add", "-b", "feature/x", live)
	writeFixture(t, live, "run.out", "ignored\n")

	q.WorktreePath, q.Branch = live, "feature/x"
	if work, err := FindUnsavedWork(context.Background(), q); err != nil || work.Kind != domain.UnsavedNone {
		t.Fatalf("FindUnsavedWork(worktree) = %+v, %v; its ignored files hold nothing", work, err)
	}

	q.WorktreePath = filepath.Dir(live)
	if work, err := FindUnsavedWork(context.Background(), q); err == nil {
		t.Fatalf("FindUnsavedWork(directory above it) = %+v, want an error", work)
	}
}
