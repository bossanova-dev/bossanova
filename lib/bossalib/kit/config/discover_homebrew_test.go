package config

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Every caller persists discovered paths, so a Homebrew install must hand out the
// opt path rather than the versioned keg path the resolved binary lives in.
func TestDiscoverPluginsReturnsHomebrewOptPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Homebrew opt-symlink layout is macOS/Linux only")
	}
	tmp := t.TempDir()
	keg := filepath.Join(tmp, "Cellar", "bossanova", "1.193.0")
	binDir := filepath.Join(keg, "bin")
	pluginDir := filepath.Join(keg, "libexec", "plugins")
	for _, d := range []string{binDir, pluginDir, filepath.Join(tmp, "opt")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "bossd-plugin-alpha"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(keg, filepath.Join(tmp, "opt", "bossanova")); err != nil {
		t.Fatal(err)
	}

	plugins, _ := discoverPluginsFrom(binDir, activePolicy())
	want := filepath.Join(tmp, "opt", "bossanova", "libexec", "plugins", "bossd-plugin-alpha")
	if len(plugins) != 1 || plugins[0].Path != want {
		t.Fatalf("want one plugin at %q, got %+v", want, plugins)
	}
}

func TestDiscoverPluginsFromStagedPrefixFindsSiblingLibexec(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("staged bossd Homebrew prefix layout is Unix only")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	appDataDir, err := DefaultAppDataDir()
	if err != nil {
		t.Fatal(err)
	}
	stagedBossd := filepath.Join(appDataDir, "bin", "bossd")
	if err := os.MkdirAll(filepath.Dir(stagedBossd), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stagedBossd, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	prefix := t.TempDir()
	prefixBin := filepath.Join(prefix, "bin")
	pluginDir := filepath.Join(prefix, "libexec", "plugins")
	for _, d := range []string{prefixBin, pluginDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	prefixBossd := filepath.Join(prefixBin, "bossd")
	if err := os.WriteFile(prefixBossd, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	pluginBytes := []byte("#!/bin/sh\n")
	pluginPath := filepath.Join(pluginDir, "bossd-plugin-claude")
	if err := os.WriteFile(pluginPath, pluginBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(pluginBytes)
	sumBody := hex.EncodeToString(sum[:]) + "  bossd-plugin-claude\n"
	if err := os.WriteFile(filepath.Join(pluginDir, "plugins.sum"), []byte(sumBody), 0o644); err != nil {
		t.Fatal(err)
	}

	origExe, origLook := osExecutable, lookPathBossd
	t.Cleanup(func() {
		osExecutable = origExe
		lookPathBossd = origLook
	})

	policy := discoveryPolicy{requireSafePerms: true, verifyChecksums: true}
	osExecutable = func() (string, error) { return stagedBossd, nil }
	lookPathBossd = func() (string, error) { return prefixBossd, nil }

	plugins, rej := discoverPluginsFromStagedPrefix(policy)
	if len(rej) != 0 {
		t.Fatalf("unexpected rejections: %+v", rej)
	}
	wantPath, err := filepath.EvalSymlinks(pluginPath)
	if err != nil {
		wantPath = pluginPath
	}
	if len(plugins) != 1 || plugins[0].Name != "claude" || plugins[0].Path != wantPath {
		t.Fatalf("want claude plugin at %q, got %+v", wantPath, plugins)
	}

	lookPathBossd = func() (string, error) { return "bin/bossd", nil }
	if got, gotRej := discoverPluginsFromStagedPrefix(policy); len(got) != 0 || len(gotRej) != 0 {
		t.Fatalf("relative PATH bossd must be ignored, got plugins=%+v rej=%+v", got, gotRej)
	}

	osExecutable = func() (string, error) { return filepath.Join(home, "custom", "bossd"), nil }
	lookPathBossd = func() (string, error) { return prefixBossd, nil }
	if got, gotRej := discoverPluginsFromStagedPrefix(policy); len(got) != 0 || len(gotRej) != 0 {
		t.Fatalf("non-staged executable must not fall back to PATH, got plugins=%+v rej=%+v", got, gotRej)
	}
}
