package setupscript

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteLegacyScriptRefusesSymlinkedBossDir(t *testing.T) {
	for _, inside := range []bool{false, true} {
		t.Run(map[bool]string{false: "outside", true: "inside"}[inside], func(t *testing.T) {
			worktree := t.TempDir()
			target := t.TempDir()
			if inside {
				target = filepath.Join(worktree, "target")
				if err := os.Mkdir(target, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			sentinel := filepath.Join(target, "setup.sh")
			if err := os.WriteFile(sentinel, []byte("sentinel"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(worktree, ".boss")); err != nil {
				t.Fatal(err)
			}
			if _, err := writeLegacyScript(worktree, "echo changed"); !errors.Is(err, ErrInvalidSpec) {
				t.Errorf("writeLegacyScript = %v, want ErrInvalidSpec", err)
			}
			body, err := os.ReadFile(sentinel)
			if err != nil || string(body) != "sentinel" {
				t.Fatalf("sentinel = %q, %v", body, err)
			}
		})
	}
}

func TestWriteLegacyScriptRefusesSymlinkedScriptFile(t *testing.T) {
	worktree := t.TempDir()
	if err := os.Mkdir(filepath.Join(worktree, ".boss"), 0o700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(t.TempDir(), "script")
	if err := os.WriteFile(sentinel, []byte("sentinel"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sentinel, filepath.Join(worktree, ".boss", "setup.sh")); err != nil {
		t.Fatal(err)
	}
	if _, err := writeLegacyScript(worktree, "echo changed"); !errors.Is(err, ErrInvalidSpec) {
		t.Errorf("writeLegacyScript = %v, want ErrInvalidSpec", err)
	}
	body, err := os.ReadFile(sentinel)
	if err != nil || string(body) != "sentinel" {
		t.Fatalf("sentinel = %q, %v", body, err)
	}
}

func TestWriteLegacyScriptReplacesRegularFile(t *testing.T) {
	worktree := t.TempDir()
	if err := os.Mkdir(filepath.Join(worktree, ".boss"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(worktree, ".boss", "setup.sh")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	old, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = old.Close() }()
	got, err := writeLegacyScript(worktree, "echo new")
	if err != nil || got != path {
		t.Fatalf("writeLegacyScript = %q, %v", got, err)
	}
	body, err := os.ReadFile(path)
	if err != nil || string(body) != "#!/bin/sh\nset -e\necho new" {
		t.Fatalf("script = %q, %v", body, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("script info = %v, %v", info, err)
	}
	oldBody := make([]byte, 3)
	if _, err := old.Read(oldBody); err != nil || string(oldBody) != "old" {
		t.Fatalf("replaced file = %q, %v; want original inode unchanged", oldBody, err)
	}
}
