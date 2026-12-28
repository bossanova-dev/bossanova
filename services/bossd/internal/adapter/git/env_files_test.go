package git

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rs/zerolog"
)

// Proves repos.AC553401.
func TestCopyEnvFiles_Repos_AC553401(t *testing.T) {
	repo, worktree := t.TempDir(), filepath.Join(t.TempDir(), "session")
	writeFixture(t, repo, ".gitignore", ".env*\n!.env.example\nnode_modules/\n")
	writeFixture(t, repo, ".env.example", "TOKEN=\n")
	writeFixture(t, repo, "api/main.go", "package main\n")
	gitOutput(t, repo, "init", "-q")
	gitOutput(t, repo, "add", ".")
	gitOutput(t, repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "one")
	gitOutput(t, repo, "worktree", "add", "-q", "-b", "session", worktree)
	writeFixture(t, repo, ".env", "TOKEN=1\n")
	writeFixture(t, repo, ".env.local", "OLD=1\n")
	writeFixture(t, worktree, ".env.local", "MINE=1\n")
	writeFixture(t, repo, "api/.env", "API=1\n")
	writeFixture(t, repo, "node_modules/pkg/.env", "NO=1\n")
	outside := t.TempDir()
	writeFixture(t, outside, "secret", "S=1\n")
	if err := os.Symlink(filepath.Join(outside, "secret"), filepath.Join(repo, ".env.link")); err != nil {
		t.Fatal(err)
	}

	m := NewManager(zerolog.Nop())
	if _, err := m.runAndLogSetup(t.Context(), setupRunOpts{RepoPath: repo, Worktree: worktree}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(worktree, ".env")); !os.IsNotExist(err) {
		t.Fatalf("with the setting off, .env: %v, want none", err)
	}
	if _, err := m.runAndLogSetup(t.Context(), setupRunOpts{RepoPath: repo, Worktree: worktree, ShouldCopyEnvFiles: true}); err != nil {
		t.Fatal(err)
	}

	for file, want := range map[string]string{".env": "TOKEN=1\n", "api/.env": "API=1\n", ".env.local": "MINE=1\n"} {
		got, err := os.ReadFile(filepath.Join(worktree, file)) // #nosec G304 -- a test fixture
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", file, got, err, want)
		}
	}
	for _, file := range []string{".env.link", "node_modules"} {
		if _, err := os.Lstat(filepath.Join(worktree, file)); !os.IsNotExist(err) {
			t.Errorf("%s: %v, want none", file, err)
		}
	}
	info, err := os.Stat(filepath.Join(worktree, ".env"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf(".env mode = %v, %v; want 0600", info, err)
	}
}

// A branch without the ignore rule would let a session commit the secrets.
func TestCopyEnvFilesLeavesOutWhatTheBranchDoesNotIgnore_Repos_AC553402(t *testing.T) {
	repo, worktree := t.TempDir(), filepath.Join(t.TempDir(), "session")
	writeFixture(t, repo, "README.md", "one\n")
	gitOutput(t, repo, "init", "-q")
	gitOutput(t, repo, "add", ".")
	gitOutput(t, repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "one")
	gitOutput(t, repo, "worktree", "add", "-q", "-b", "session", worktree)
	writeFixture(t, repo, ".gitignore", ".env\n")
	writeFixture(t, repo, ".env", "TOKEN=1\n")

	copied, err := copyIgnoredEnvFiles(t.Context(), repo, worktree)

	if slices.Contains(copied, ".env") || err == nil {
		t.Errorf("copied %v, %v; want nothing and an error naming it", copied, err)
	}
}
