package e2e_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/recurser/boss/internal/tuitest"
)

func TestJourney_RepoSettings_AC271501_SetupScreenAfterAdd(t *testing.T) {
	if testing.Short() {
		t.Skip("slow TUI journey; run cd services/boss && go test -race ./e2e -run TestJourney_RepoSettings_AC271501")
	}
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", dir}, args...)...)
		c.WaitDelay = time.Second
		out, e := c.CombinedOutput()
		if e != nil {
			t.Fatalf("git %v: %v: %s", args, e, out)
		}
		return string(out)
	}
	git("init", "--initial-branch=main")
	git("config", "commit.gpgsign", "false")
	git("config", "user.name", "Setup Test")
	git("config", "user.email", "setup@example.test")
	git("commit", "--allow-empty", "-m", "initial")
	h := tuitest.New(t)
	wait := func(s string) {
		t.Helper()
		if e := h.Driver.WaitForText(waitTimeout, s); e != nil {
			t.Fatal(e)
		}
	}
	send := func(s string) {
		t.Helper()
		if e := h.Driver.SendString(s); e != nil {
			t.Fatal(e)
		}
	}
	wait("Welcome to Bossanova")
	send("\r")
	wait("Open project")
	send("\r")
	wait("Path")
	send("\x01\x0b")
	send(dir)
	send("\r")
	wait("Setup command")
	// Advance over name, setup script, trust, merge strategy and automation.
	send("\t\t\t\t\t")
	wait("Add Repository")
	send("\r")
	wait("Repository setup:")
	wait("Setting")
	wait("Source")
	wait("looks good")
	send("\r")
	wait("no active sessions")
	if out := git("status", "--porcelain"); strings.TrimSpace(out) != "" {
		t.Fatalf("accept wrote repository files: %s", out)
	}
	for _, name := range []string{".boss-skills.json", ".boss-project.json"} {
		if _, e := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(e) {
			t.Fatalf("%s unexpectedly exists or cannot be checked: %v", name, e)
		}
	}
}
