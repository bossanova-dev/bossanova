package git

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossd/internal/domain"
)

// setupWorktree is a worktree whose repository ran a setup script.
type setupWorktree struct {
	repo, path, branch, script string
	opts                       CreateOpts
}

func newSetupWorktree(t *testing.T, script string) setupWorktree {
	t.Helper()
	repo := initTestRepo(t)
	writeFile(t, repo, ".gitignore", ".env\ngenerated/\nnode_modules/\n")
	writeFile(t, repo, "lock.txt", "v1\n")
	writeFile(t, repo, "other.txt", "v1\n")
	mustGit(t, repo, "add", ".gitignore", "lock.txt", "other.txt")
	mustGit(t, repo, "-c", "commit.gpgsign=false", "commit", "-m", "tracked files")
	mustGit(t, repo, "push", "origin", "main")
	w := setupWorktree{repo: repo, script: script, opts: CreateOpts{
		RepoID: "repo-1", RepoPath: repo, BaseBranch: "main", RepoName: "my-repo", Title: "Setup left",
		WorktreeBaseDir: filepath.Join(t.TempDir(), "worktrees"), SetupScript: &script,
	}}
	result, err := NewManager(zerolog.Nop()).Create(context.Background(), w.opts)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if result.SetupErr != nil {
		t.Fatalf("setup: %v", result.SetupErr)
	}
	w.path, w.branch = result.WorktreePath, result.BranchName
	return w
}

// unsaved is the first thing that exists only in the worktree: what holds its
// removal, or else a file git ignores, which only a move takes along.
func (w setupWorktree) unsaved(t *testing.T) domain.UnsavedWork {
	t.Helper()
	q := domain.UnsavedWorkQuery{
		WorktreePath: w.path, RepoPath: w.repo, Branch: w.branch, DefaultBranch: "main", KeepsBranches: true,
	}
	work, err := FindUnsavedWork(context.Background(), q)
	if err != nil {
		t.Fatalf("FindUnsavedWork: %v", err)
	}
	if work.Kind != domain.UnsavedNone {
		return work
	}
	moved, err := ignoredWork(context.Background(), q)
	if err != nil {
		t.Fatalf("ignoredWork: %v", err)
	}
	if len(moved) > 0 {
		return domain.UnsavedWork{Kind: domain.UnsavedFiles, Path: moved[0]}
	}
	return work
}

func (w setupWorktree) write(t *testing.T, name, content string) {
	t.Helper()
	path := filepath.Join(w.path, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, w.path, name, content)
}

// configScript leaves a .env, an untracked config, a link, installed packages
// and more ignored files than the main-checkout comparison looks at.
const configScript = `mkdir -p generated node_modules/pkg config && echo A=1 > .env && echo x > config/local.toml` +
	` && ln -s ../.env config/env && echo d > node_modules/pkg/index.js` +
	` && i=0; while [ $i -lt 250 ]; do i=$((i+1)); echo $i > generated/$i; done`

func TestFilesAsSetupLeftThemAreNotWork_Sessions_AC309107(t *testing.T) {
	t.Run("untouched", func(t *testing.T) {
		w := newSetupWorktree(t, configScript)

		if work := w.unsaved(t); work.Kind != domain.UnsavedNone {
			t.Fatalf("work = %+v, want none", work)
		}
		if tracked := SetupResidue(w.path); tracked != nil {
			t.Fatalf("SetupResidue = %v; finalize reads tracked files only", tracked)
		}
		for path := range readSetupRecord(w.path).Untracked {
			if strings.HasPrefix(path, "node_modules/") {
				t.Fatalf("recorded a rebuildable file: %s", path)
			}
		}
	})

	for name, tc := range map[string]struct {
		change func(t *testing.T, w setupWorktree)
		want   string
	}{
		"an edited file": {func(t *testing.T, w setupWorktree) { w.write(t, ".env", "A=2\n") }, ".env"},
		"a new file":     {func(t *testing.T, w setupWorktree) { w.write(t, "generated/mine", "work\n") }, "generated/mine"},
		"a repointed link": {func(t *testing.T, w setupWorktree) {
			w.write(t, "generated/mine", "work\n")
			link := filepath.Join(w.path, "config", "env")
			if err := os.Remove(link); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("../generated/mine", link); err != nil {
				t.Fatal(err)
			}
		}, "config/env"},
	} {
		t.Run(name+" is work", func(t *testing.T) {
			w := newSetupWorktree(t, configScript)
			tc.change(t, w)

			if work := w.unsaved(t); work != (domain.UnsavedWork{Kind: domain.UnsavedFiles, Path: tc.want}) {
				t.Fatalf("work = %+v, want %s", work, tc.want)
			}
		})
	}

	t.Run("a record from before lists tracked files only", func(t *testing.T) {
		w := newSetupWorktree(t, `echo v2 > lock.txt && echo A=1 > .env`)
		digest, _ := contentDigest(filepath.Join(w.path, "lock.txt"))
		w.write(t, setupResidueFile, `{"files":{"lock.txt":"`+digest+`"}}`)

		if got := SetupResidue(w.path); !slices.Equal(got, []string{"lock.txt"}) {
			t.Fatalf("SetupResidue = %v, want lock.txt", got)
		}
		if work := w.unsaved(t); work != (domain.UnsavedWork{Kind: domain.UnsavedFiles, Path: ".env"}) {
			t.Fatalf("work = %+v, want .env", work)
		}
	})
}

func TestSetupRecordIsBounded_Sessions_AC309107(t *testing.T) {
	t.Run("bytes", func(t *testing.T) {
		// A sparse file past the byte bound.
		w := newSetupWorktree(t, `echo A=1 > .env && dd if=/dev/null of=big bs=1 seek=300000000 2>/dev/null`)

		record := readSetupRecord(w.path).Untracked
		if record[".env"] == "" || record["big"] != "" {
			t.Fatalf("record = %v, want .env and not big", record)
		}
		if work := w.unsaved(t); work != (domain.UnsavedWork{Kind: domain.UnsavedFiles, Path: "big"}) {
			t.Fatalf("work = %+v, want big", work)
		}
	})

	t.Run("files", func(t *testing.T) {
		w := newSetupWorktree(t,
			`mkdir generated && i=0; while [ $i -lt 5001 ]; do i=$((i+1)); echo $i > generated/$i; done`)

		if got := len(readSetupRecord(w.path).Untracked); got != maxSetupLeftFiles {
			t.Fatalf("recorded %d files, want %d", got, maxSetupLeftFiles)
		}
		// The one left out is compared with the main checkout, and is not there.
		if work := w.unsaved(t); work.Kind != domain.UnsavedFiles {
			t.Fatalf("work = %+v, want the file over the bound", work)
		}
	})
}

// rerunScript changes something on every run: a tracked file, and an ignored
// log. It writes .env only when there is none, and a second file on a rerun.
const rerunScript = `mkdir -p generated; [ -f generated/runs ] && echo s > generated/second;` +
	` [ -f .env ] || echo A=1 > .env; echo run >> generated/runs; echo run >> lock.txt`

func TestSetupRunningAgainDoesNotClaimEarlierWork_Sessions_AC309108(t *testing.T) {
	w := newSetupWorktree(t, rerunScript)
	w.write(t, ".env", "A=1\nMINE=1\n")
	w.write(t, "generated/notes", "work\n")
	w.write(t, "other.txt", "my change\n")

	resurrected, err := NewManager(zerolog.Nop()).Resurrect(context.Background(), ResurrectOpts{
		RepoPath: w.repo, WorktreePath: w.path, BranchName: w.branch, BaseBranch: "main", SetupScript: &w.script,
	})
	if err != nil || resurrected.SetupErr != nil {
		t.Fatalf("Resurrect: %v %v", err, resurrected)
	}

	record := readSetupRecord(w.path).Untracked
	for _, path := range []string{".env", "generated/notes"} {
		if record[path] != "" {
			t.Errorf("%s was there before and is recorded as setup output", path)
		}
	}
	for _, path := range []string{"generated/runs", "generated/second"} {
		if record[path] == "" {
			t.Errorf("%s is this run's output and is not recorded", path)
		}
	}
	if got := SetupResidue(w.path); !slices.Equal(got, []string{"lock.txt"}) {
		t.Errorf("SetupResidue = %v, want lock.txt alone", got)
	}
}

func TestSetupRunningAgainClaimsOnlyUntouchedFilesWhenItCannotList_Sessions_AC309108(t *testing.T) {
	w := newSetupWorktree(t, `echo A=1 > .env; echo v2 > lock.txt`)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	claim := claimAfterRerun(ctx, w.path)

	for path, want := range map[string]bool{".env": true, "lock.txt": true, "new-file": false} {
		if got := claim(path); got != want {
			t.Errorf("claim(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestAdoptingAPreparedWorktreeKeepsItsRecord_Sessions_AC309108(t *testing.T) {
	ctx := context.Background()
	w := newSetupWorktree(t, `mkdir -p generated; echo run >> generated/runs`)
	head, err := PreparedWorktreeHead(ctx, w.path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := WritePreparedWorktreeMarker(ctx, w.path, PreparedWorktreeMarker{
		Version: 1, SessionID: "s", RepoID: "repo-1", Branch: w.branch, IsBranchCreated: true,
		HeadSHA: head, BaseBranch: "main", KeptAt: now, KeptUntil: now.Add(time.Hour), Reason: "test",
	}); err != nil {
		t.Fatal(err)
	}
	w.write(t, "generated/zz-notes", "work\n")

	again, err := NewManager(zerolog.Nop()).Create(ctx, w.opts)

	if err != nil || !again.Reused {
		t.Fatalf("Create = %+v, %v; want the prepared worktree adopted", again, err)
	}
	if work := w.unsaved(t); work != (domain.UnsavedWork{Kind: domain.UnsavedFiles, Path: "generated/zz-notes"}) {
		t.Fatalf("work = %+v, want the file written before adoption", work)
	}
}
