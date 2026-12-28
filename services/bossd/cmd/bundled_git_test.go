package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Proves onboarding-auth.AC551801.
func TestBundledGitOnlyWithoutApples(t *testing.T) {
	data := t.TempDir()
	apples := filepath.Join(t.TempDir(), "git")
	if got := bundledGitDir(data, []string{apples}); got != "" {
		t.Fatalf("no git was brought, got %q", got)
	}
	bin := filepath.Join(data, "developer", "usr", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "xcrun"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, want := bundledGitDir(data, []string{apples}), filepath.Join(data, "developer"); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if err := os.WriteFile(apples, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := bundledGitDir(data, []string{apples}); got != "" {
		t.Fatalf("Apple's own git wins, got %q", got)
	}
}
