package claudetranscript

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProjectKey(t *testing.T) {
	tests := []struct {
		name string
		path string
		want string
	}{
		{
			name: "simple path",
			path: "/Users/dave/foo",
			want: "-Users-dave-foo",
		},
		{
			name: "dotfile directory",
			path: "/Users/dave/Code/.worktrees/boss/my-branch",
			want: "-Users-dave-Code--worktrees-boss-my-branch",
		},
		{
			name: "multiple dots in path",
			path: "/Users/dave/.config/.local/share",
			want: "-Users-dave--config--local-share",
		},
		{
			name: "dot in filename",
			path: "/Users/dave/my.project/src",
			want: "-Users-dave-my-project-src",
		},
		{
			name: "real worktree path",
			path: "/Users/dave/Code/.worktrees/boss/blk-894-intelligent-home-screen-show-selection",
			want: "-Users-dave-Code--worktrees-boss-blk-894-intelligent-home-screen-show-selection",
		},
		{
			name: "no dots",
			path: "/Users/dave/Documents/Code/bossanova",
			want: "-Users-dave-Documents-Code-bossanova",
		},
		{
			name: "windows path",
			path: `C:\Users\dave\Code\.worktrees\foo`,
			want: "C--Users-dave-Code--worktrees-foo",
		},
		{
			// Regression: a repo registered with a trailing slash must encode
			// to the same key as its clean form, or --resume silently breaks
			// (Claude keys off the normalized getcwd, which has no trailing /).
			name: "trailing slash",
			path: "/Users/dave/Documents/Code/bossanova/",
			want: "-Users-dave-Documents-Code-bossanova",
		},
		{
			name: "redundant slashes",
			path: "/Users/dave//Code/foo",
			want: "-Users-dave-Code-foo",
		},
		{
			// Regression (the "Session ID already in use" bug): Claude folds "_"
			// to "-", so a worktree containing an underscore must too, or
			// TranscriptExists misses the file and the attach picks --session-id
			// (create) over --resume and collides with the existing transcript.
			name: "underscore in path",
			path: "/Users/dave/.bossanova/worktrees/bossanova/dave/bos-465-harden-bossd-rlimit_nofile-so-dev-mode",
			want: "-Users-dave--bossanova-worktrees-bossanova-dave-bos-465-harden-bossd-rlimit-nofile-so-dev-mode",
		},
		{
			name: "assorted non-alphanumerics all fold to dash",
			path: "/Users/dave/Code/a_b c@d~e",
			want: "-Users-dave-Code-a-b-c-d-e",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ProjectKey(tt.path)
			if got != tt.want {
				t.Errorf("ProjectKey(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

const sessionID = "0199a3c1-7b2e-7d40-9c55-000000000009"

// linkedRepo returns one repo as Claude sees it and as reached through a
// symlinked parent, with HOME pointed at a fresh directory.
func linkedRepo(t *testing.T) (physical, linked string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	physical = filepath.Join(root, "Code", "answers")
	if err := os.MkdirAll(physical, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "Code"), filepath.Join(root, "Linked")); err != nil {
		t.Fatal(err)
	}
	return physical, filepath.Join(root, "Linked", "answers")
}

func writeTranscript(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(os.Getenv("HOME"), ".claude", "projects", ProjectKey(dir), sessionID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertPath(t *testing.T, dir, want string) {
	t.Helper()
	got, err := Path(dir, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("Path(%q) = %q, want %q", dir, got, want)
	}
}

func TestPathThroughSymlink(t *testing.T) {
	t.Run("filed under the target", func(t *testing.T) {
		physical, linked := linkedRepo(t)
		assertPath(t, linked, writeTranscript(t, physical))
	})
	t.Run("filed before the path became a symlink", func(t *testing.T) {
		_, linked := linkedRepo(t)
		assertPath(t, linked, writeTranscript(t, linked))
	})
	t.Run("target wins when both exist", func(t *testing.T) {
		physical, linked := linkedRepo(t)
		writeTranscript(t, linked)
		assertPath(t, linked, writeTranscript(t, physical))
	})
	t.Run("worktree removed since", func(t *testing.T) {
		physical, linked := linkedRepo(t)
		gone := filepath.Join("worktrees", "gone")
		assertPath(t, filepath.Join(linked, gone), writeTranscript(t, filepath.Join(physical, gone)))
	})
	t.Run("not written yet", func(t *testing.T) {
		physical, linked := linkedRepo(t)
		want := filepath.Join(os.Getenv("HOME"), ".claude", "projects", ProjectKey(physical), sessionID+".jsonl")
		assertPath(t, linked, want)
	})
}

func TestPathRejectsTraversal(t *testing.T) {
	for _, id := range []string{"../escape", "a/b", `a\b`} {
		if got, err := Path("/tmp/wt", id); err == nil {
			t.Errorf("Path(_, %q) = %q, want an error", id, got)
		}
	}
}
