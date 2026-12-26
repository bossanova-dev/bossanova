package git

import (
	"context"
	"os"
	"path/filepath"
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
	}{
		{"clean", func(*testing.T, *domain.UnsavedWorkQuery) {}, domain.UnsavedNone},
		{"modified tracked file", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeFixture(t, q.WorktreePath, "tracked.txt", "two\n")
		}, domain.UnsavedChanges},
		{"assume-unchanged file", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			mustGit(t, q.WorktreePath, "update-index", "--assume-unchanged", "tracked.txt")
			writeFixture(t, q.WorktreePath, "tracked.txt", "two\n")
		}, domain.UnsavedChanges},
		{"untracked file", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeFixture(t, q.WorktreePath, "notes.md", "mine\n")
		}, domain.UnsavedFiles},
		{"ignored notes folder", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeFixture(t, q.WorktreePath, ".claude/scratch/day1.md", "days of work\n")
		}, domain.UnsavedFiles},
		{"ignored node_modules", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, "node_modules/")
			writeFixture(t, q.WorktreePath, "node_modules/pkg/index.js", "x\n")
			writeFixture(t, q.WorktreePath, "web/node_modules/pkg/index.js", "x\n")
		}, domain.UnsavedNone},
		{"new script in bin, not ignored", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeFixture(t, q.WorktreePath, "bin/deploy.sh", "echo hours of work\n")
		}, domain.UnsavedFiles},
		{"new file in dist, not ignored", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeFixture(t, q.WorktreePath, "dist/notes.md", "mine\n")
		}, domain.UnsavedFiles},
		{"new file in node_modules, not ignored", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeFixture(t, q.WorktreePath, "node_modules/pkg/patch.js", "mine\n")
		}, domain.UnsavedFiles},
		{"ignored bin with a hand-written script", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, "bin/")
			writeExecutable(t, q.WorktreePath, "bin/deploy.sh", "#!/bin/sh\necho mine\n")
		}, domain.UnsavedFiles},
		{"ignored bin with only built programs", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, "bin/")
			writeExecutable(t, q.WorktreePath, "bin/linux", "\x7fELF\x02\x01\x01")
			writeExecutable(t, q.WorktreePath, "bin/darwin", "\xcf\xfa\xed\xfe\x0c\x00")
		}, domain.UnsavedNone},
		{"built program ignored by its own name", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, "/bin/boss")
			writeExecutable(t, q.WorktreePath, "bin/boss", "\xcf\xfa\xed\xfe\x0c\x00")
		}, domain.UnsavedNone},
		{"built program in bin, not ignored", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeExecutable(t, q.WorktreePath, "bin/tool", "\x7fELF\x02\x01\x01")
		}, domain.UnsavedFiles},
		{"ignored bin file with a binary header but not executable", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, "bin/")
			writeFixture(t, q.WorktreePath, "bin/capture", "\x7fELF\x02\x01\x01")
		}, domain.UnsavedFiles},
		{"ignored dist", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			ignore(t, q, "dist/")
			writeFixture(t, q.WorktreePath, "dist/app.js", "x\n")
		}, domain.UnsavedNone},
		{"copy of the main checkout's file", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeFixture(t, q.RepoPath, ".env", "TOKEN=1\n")
			writeFixture(t, q.WorktreePath, ".env", "TOKEN=1\n")
		}, domain.UnsavedNone},
		{"edited copy of the main checkout's file", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			writeFixture(t, q.RepoPath, ".env", "TOKEN=1\n")
			writeFixture(t, q.WorktreePath, ".env", "TOKEN=2\n")
		}, domain.UnsavedFiles},
		{"symlink out of the worktree", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			if err := os.Symlink(t.TempDir(), filepath.Join(q.WorktreePath, "bazel-out.out")); err != nil {
				t.Fatal(err)
			}
		}, domain.UnsavedNone},
		{"unpushed commit", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			mustGit(t, q.WorktreePath, "commit", "--allow-empty", "-m", "local")
		}, domain.UnsavedCommits},
		{"commit on a deleted remote branch, known published", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			mustGit(t, q.WorktreePath, "commit", "--allow-empty", "-m", "merged")
			q.PublishedSHAs = []string{mustGit(t, q.WorktreePath, "rev-parse", "HEAD")}
		}, domain.UnsavedNone},
		{"locked worktree", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			mustGit(t, q.RepoPath, "worktree", "lock", q.WorktreePath)
		}, domain.UnsavedState},
		{"missing worktree", func(t *testing.T, q *domain.UnsavedWorkQuery) {
			q.WorktreePath = filepath.Join(t.TempDir(), "gone")
		}, domain.UnsavedNone},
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
