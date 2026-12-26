package git

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

func createWithSetupScript(t *testing.T, script string, tracked map[string]string) string {
	t.Helper()
	repoDir := initTestRepo(t)
	for name, content := range tracked {
		writeFile(t, repoDir, name, content)
		mustGit(t, repoDir, "add", name)
	}
	if len(tracked) > 0 {
		mustGit(t, repoDir, "-c", "commit.gpgsign=false", "commit", "-m", "tracked files")
		mustGit(t, repoDir, "push", "origin", "main")
	}
	result, err := NewManager(zerolog.Nop()).Create(context.Background(), CreateOpts{
		RepoPath:        repoDir,
		BaseBranch:      "main",
		WorktreeBaseDir: filepath.Join(t.TempDir(), "worktrees"),
		RepoName:        "my-repo",
		Title:           "Setup residue",
		SetupScript:     &script,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return result.WorktreePath
}

func TestSetupResidueCountsOnlyFilesUntouchedSinceSetup_Sessions_AC236401_AC236402(t *testing.T) {
	wt := createWithSetupScript(t, `printf '{"v":2}\n' > lock.json && rm gone.txt`, map[string]string{
		"lock.json": "{}\n",
		"gone.txt":  "x\n",
		"notes.txt": "a\n",
	})

	if got, want := SetupResidue(wt), []string{"gone.txt", "lock.json"}; !slices.Equal(got, want) {
		t.Fatalf("SetupResidue after setup = %v, want %v", got, want)
	}
	status, err := NewManager(zerolog.Nop()).Status(context.Background(), wt)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if strings.Contains(status, ".boss") {
		t.Fatalf("the residue record shows up in git status:\n%s", status)
	}

	writeFile(t, wt, "lock.json", "{\"v\":3}\n")
	writeFile(t, wt, "notes.txt", "b\n")
	if got, want := SetupResidue(wt), []string{"gone.txt"}; !slices.Equal(got, want) {
		t.Fatalf("SetupResidue after session edits = %v, want %v (an edited file is session work)", got, want)
	}
}

func TestSetupResidueIsEmptyWhenSetupLeavesTrackedFilesAlone(t *testing.T) {
	for name, script := range map[string]string{"an untracked file": `echo hi > untracked.txt`, "nothing": `true`} {
		t.Run(name, func(t *testing.T) {
			wt := createWithSetupScript(t, script, map[string]string{"lock.json": "{}\n"})

			if got := SetupResidue(wt); got != nil {
				t.Fatalf("SetupResidue = %v, want nil", got)
			}
			_, err := os.Stat(filepath.Join(wt, setupResidueFile))
			if name == "nothing" && !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("a record exists with nothing to record: %v", err)
			}
		})
	}
}

func TestStatusKeepsTheFirstUnstagedEntryIntact(t *testing.T) {
	wt := createWithSetupScript(t, `true`, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	writeFile(t, wt, "a.txt", "changed\n")
	writeFile(t, wt, "b.txt", "changed\n")

	status, err := NewManager(zerolog.Nop()).Status(context.Background(), wt)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if want := " M a.txt\n M b.txt"; status != want {
		t.Fatalf("Status = %q, want %q", status, want)
	}
}

func TestWriteSetupResidueRefusesSymlinkedBossDir(t *testing.T) {
	for _, destination := range []string{"directory", "record"} {
		for _, remove := range []bool{false, true} {
			t.Run(destination+map[bool]string{false: "/write", true: "/remove"}[remove], func(t *testing.T) {
				wt, outside := t.TempDir(), t.TempDir()
				sentinel := filepath.Join(outside, "setup-residue.json")
				writeFile(t, outside, "setup-residue.json", "sentinel")
				if destination == "directory" {
					if err := os.Symlink(outside, filepath.Join(wt, ".boss")); err != nil {
						t.Fatal(err)
					}
				} else {
					if err := os.Mkdir(filepath.Join(wt, ".boss"), 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(sentinel, filepath.Join(wt, setupResidueFile)); err != nil {
						t.Fatal(err)
					}
				}
				var paths []string
				if !remove {
					writeFile(t, wt, "lock.json", "changed")
					paths = []string{"lock.json"}
				}
				if _, err := WriteSetupResidue(wt, paths); err == nil {
					t.Error("WriteSetupResidue accepted a symlink")
				}
				body, err := os.ReadFile(sentinel)
				if err != nil || string(body) != "sentinel" {
					t.Fatalf("outside record = %q, %v", body, err)
				}
				if info, err := os.Lstat(filepath.Join(wt, setupResidueFile)); err != nil || !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
					t.Fatalf("record link was changed: %v, %v", info, err)
				}
			})
		}
	}
}

func TestSetupResidueIgnoresSymlinkedRecord(t *testing.T) {
	for _, destination := range []string{"directory", "outside-record", "inside-record"} {
		t.Run(destination, func(t *testing.T) {
			wt, source := t.TempDir(), t.TempDir()
			if destination == "inside-record" {
				source = filepath.Join(wt, "target")
				if err := os.Mkdir(source, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			writeFile(t, source, "lock.json", "changed")
			if _, err := WriteSetupResidue(source, []string{"lock.json"}); err != nil {
				t.Fatal(err)
			}
			writeFile(t, wt, "lock.json", "changed")
			link := filepath.Join(source, ".boss")
			target := filepath.Join(wt, ".boss")
			if destination != "directory" {
				if err := os.Mkdir(target, 0o700); err != nil {
					t.Fatal(err)
				}
				link = filepath.Join(source, setupResidueFile)
				target = filepath.Join(wt, setupResidueFile)
			}
			if err := os.Symlink(link, target); err != nil {
				t.Fatal(err)
			}
			if got := SetupResidue(wt); len(got) != 0 {
				t.Fatalf("SetupResidue read symlinked record: %v", got)
			}
		})
	}
}
