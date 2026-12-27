package software

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/rs/zerolog"
)

// fakeBoss writes a boss that logs its arguments, then runs script.
func fakeBoss(t *testing.T, script string) (Boss, func() string) {
	t.Helper()
	dir := t.TempDir()
	path, calls := filepath.Join(dir, "boss"), filepath.Join(dir, "calls")
	body := "#!/bin/sh\necho \"$*\" >> " + calls + "\n" + script + "\n"
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil { // #nosec G306 -- a script has to be executable
		t.Fatal(err)
	}
	return Boss{Path: func() string { return path }, LogDir: dir}, func() string {
		out, _ := os.ReadFile(calls)
		return strings.TrimSpace(string(out))
	}
}

func manager(boss Commands, version string) *Manager {
	m := NewManager(boss, func(context.Context) (int, error) { return 2, nil }, zerolog.Nop())
	m.version, m.grace, m.wait = version, 0, 0
	return m
}

// settle waits for the update or restart to end, in a synctest bubble.
func settle(t *testing.T, m *Manager) Status {
	t.Helper()
	synctest.Wait()
	return m.snapshot(t.Context())
}

func TestStatusReadsTheNewestReleaseOnce(t *testing.T) {
	for name, tt := range map[string]struct {
		version, prints, latest string
		state                   State
	}{
		"behind":                   {"v1.2.0", "upgrade available: v1.2.0 -> v1.3.0", "v1.3.0", UpdateAvailable},
		"current":                  {"v1.3.0", "boss is up to date (v1.3.0)", "v1.3.0", Current},
		"only the daemon behind":   {"v1.2.0", "boss is up to date (v1.3.0)", "v1.3.0", UpdateAvailable},
		"no answer from GitHub":    {"v1.2.0", "cannot check for upgrades: rate limited", "", Unknown},
		"a daemon built elsewhere": {"v1.2.0-4-gabc", "", "", ManagedElsewhere},
	} {
		t.Run(name, func(t *testing.T) {
			boss, calls := fakeBoss(t, "echo '"+tt.prints+"'")
			m := manager(boss, tt.version)
			m.Status(t.Context())
			want := Status{Version: tt.version, Latest: tt.latest, State: tt.state, InterruptedRuns: 2}
			if got := m.Status(t.Context()); got != want {
				t.Fatalf("status = %+v, want %+v", got, want)
			}
			if tt.latest != "" && calls() != "upgrade --check" {
				t.Fatalf("looked with %q", calls())
			}
		})
	}
}

func TestUpdateInstallsThenRestartsADaemonLeftBehind_Upgrade_AC542601(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		boss, calls := fakeBoss(t, "")
		m := manager(boss, "v1.2.0")
		got, err := m.Update(t.Context())
		if err != nil || got.State != Updating {
			t.Fatalf("update = %+v, %v", got, err)
		}
		if _, err := m.Update(t.Context()); err != nil { // the second changes nothing
			t.Fatal(err)
		}
		// Nothing replaces this process, so it says so.
		if s := settle(t, m); s.State != Failed || s.Failure == "" {
			t.Fatalf("settled as %+v", s)
		}
		if calls() != "upgrade --yes\ndaemon restart" {
			t.Fatalf("ran %q", calls())
		}
	})
}

func TestAFailureSaysWhyWithoutAPath_Upgrade_AC542603(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		boss, _ := fakeBoss(t, "echo 'open /usr/local/bin/boss: permission denied' >&2; exit 1")
		m := manager(boss, "v1.2.0")
		if _, err := m.Update(t.Context()); err != nil {
			t.Fatal(err)
		}
		s := settle(t, m)
		if s.State != Failed || !strings.Contains(s.Failure, "administrator") || strings.Contains(s.Failure, "/usr") {
			t.Fatalf("settled as %+v", s)
		}
	})
}

func TestAMachineWithoutBossRefuses_Upgrade_AC542604(t *testing.T) {
	m := manager(Boss{Path: func() string { return "" }}, "v1.2.0")
	var refusal *Refusal
	if _, err := m.Update(t.Context()); !errors.As(err, &refusal) {
		t.Fatalf("update = %v", err)
	}
	if _, err := m.Restart(t.Context()); !errors.As(err, &refusal) {
		t.Fatalf("restart = %v", err)
	}
	if s := m.Status(t.Context()); s.State != ManagedElsewhere {
		t.Fatalf("status = %+v", s)
	}
}
