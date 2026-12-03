package git

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadFileAtRef(t *testing.T) {
	dir := initTestRepo(t)
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"config.json", "nested/config.json"} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(" {\"ok\":true}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runGit(t.Context(), dir, "add", "config.json", "nested/config.json"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(t.Context(), dir, "commit", "-m", "configs"); err != nil {
		t.Fatal(err)
	}
	for _, cwd := range []string{dir, filepath.Join(dir, "nested")} {
		data, found, err := ReadFileAtRef(t.Context(), cwd, "HEAD", "config.json")
		if err != nil || !found || string(data) != " {\"ok\":true}\n" {
			t.Fatalf("data=%q found=%v err=%v", data, found, err)
		}
		_, found, err = ReadFileAtRef(t.Context(), cwd, "HEAD", "absent.json")
		if err != nil || found {
			t.Fatalf("absent: found=%v err=%v", found, err)
		}
		_, _, err = ReadFileAtRef(t.Context(), cwd, "missing-branch", "config.json")
		if err == nil {
			t.Fatal("missing ref did not fail")
		}
	}
}
