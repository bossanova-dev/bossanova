package testharness_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossd/testharness"
)

func TestE2E_HarnessIgnoresInheritedSettingsPath(t *testing.T) {
	hostSettings := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(hostSettings, []byte(`{"default_agent":"antigravity"}`), 0o600); err != nil {
		t.Fatalf("write inherited settings: %v", err)
	}
	t.Setenv("BOSS_SETTINGS_PATH", hostSettings)

	h := testharness.New(t)
	ctx := context.Background()
	sess := createSessionFromStream(t, h, ctx, &pb.CreateSessionRequest{
		RepoId: registerTempRepo(t, h, ctx),
		Title:  "inherited settings path",
		Plan:   "p",
	})
	if got := sess.GetAgentName(); got != "claude" {
		t.Fatalf("session agent = %q, want claude", got)
	}
}

func TestE2E_HarnessIgnoresHomeDefaultSettings(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("BOSS_SETTINGS_PATH", "")
	t.Setenv("HOME", tmp)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, ".config"))

	defaultPath, err := config.Path()
	if err != nil {
		t.Fatalf("resolve default settings path: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(defaultPath), 0o755); err != nil {
		t.Fatalf("mkdir default settings dir: %v", err)
	}
	if err := os.WriteFile(defaultPath, []byte(`{"default_agent":"antigravity"}`), 0o600); err != nil {
		t.Fatalf("write home default settings: %v", err)
	}

	h := testharness.New(t)
	ctx := context.Background()
	sess := createSessionFromStream(t, h, ctx, &pb.CreateSessionRequest{
		RepoId: registerTempRepo(t, h, ctx),
		Title:  "home default settings",
		Plan:   "p",
	})
	if got := sess.GetAgentName(); got != "claude" {
		t.Fatalf("session agent = %q, want claude", got)
	}
}

func TestE2E_HarnessUsesOptionsSettingsPath(t *testing.T) {
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	if err := config.SaveTo(settingsPath, config.Settings{DefaultAgent: "codex"}); err != nil {
		t.Fatalf("save seeded settings: %v", err)
	}

	h := testharness.NewWithOptions(t, testharness.Options{
		SettingsPath: settingsPath,
	})
	ctx := context.Background()
	sess := createSessionFromStream(t, h, ctx, &pb.CreateSessionRequest{
		RepoId: registerTempRepo(t, h, ctx),
		Title:  "options settings path",
		Plan:   "p",
	})
	if got := sess.GetAgentName(); got != "codex" {
		t.Fatalf("session agent = %q, want codex", got)
	}
}
