//go:build linux

package daemonlife

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// writeUpgradedHomebrew lays out a Homebrew prefix just after `brew upgrade`
// moved bossanova to 2.0.0 and deleted the 1.0.0 keg. It returns the prefix.
func writeUpgradedHomebrew(t *testing.T) string {
	t.Helper()
	prefix := t.TempDir()
	keg := filepath.Join(prefix, "Cellar", "bossanova", "2.0.0")
	for _, name := range []string{"boss", "bossd", "boss-mcp"} {
		path := filepath.Join(keg, "bin", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(prefix, "opt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(keg, filepath.Join(prefix, "opt", "bossanova")); err != nil {
		t.Fatal(err)
	}
	return prefix
}

const oldBossdUnit = `[Unit]
Description=Bossanova Daemon

[Service]
ExecStart=PREFIX/Cellar/bossanova/1.0.0/bin/bossd
Restart=always
Environment="PATH=/only/in/the/install/shell:/usr/bin"

[Install]
WantedBy=default.target
`

const oldMcpUnit = `[Service]
ExecStart=PREFIX/Cellar/bossanova/1.0.0/bin/boss-mcp --http 127.0.0.1:9999
Restart=always
`

func writeUnit(t *testing.T, name, unit string) string {
	t.Helper()
	path := filepath.Join(os.Getenv("HOME"), ".config", "systemd", "user", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(unit), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// loadedUnits fakes the systemd user manager's one relevant property: it acts
// on the unit as it was at the last daemon-reload, not as it is on disk.
type loadedUnits struct {
	t      *testing.T
	loaded map[string]string
	calls  []string
	mcpPID string
}

func fakeSystemd(t *testing.T) *loadedUnits {
	t.Helper()
	s := &loadedUnits{t: t, loaded: map[string]string{}, mcpPID: "0"}
	s.reload()
	original := runSystemctl
	t.Cleanup(func() { runSystemctl = original })
	runSystemctl = func(args ...string) ([]byte, error) {
		verb, unit := args[1], args[len(args)-1]
		switch verb {
		case "daemon-reload":
			s.reload()
		case "is-active":
			if unit == McpServiceName && s.mcpPID != "0" {
				return []byte("active\n"), nil
			}
			return []byte("inactive\n"), errors.New("exit status 3")
		case "show":
			return []byte("MainPID=" + s.mcpPID + "\n"), nil
		default:
			s.calls = append(s.calls, verb+" "+unit)
			if binary := s.binary(unit); verb != "stop" && verb != "disable" {
				if _, err := os.Stat(binary); err != nil {
					return []byte("status=203/EXEC"), err
				}
			}
			if unit == ServiceName && !strings.Contains(s.loaded[unit], "\nKillMode=process\n") {
				t.Errorf("systemctl %s %s with KillMode=control-group kills every running chat", verb, unit)
			}
		}
		return nil, nil
	}
	return s
}

func (s *loadedUnits) reload() {
	for _, name := range []string{ServiceName, McpServiceName} {
		data, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".config", "systemd", "user", name))
		if err == nil {
			s.loaded[name] = string(data)
		}
	}
}

func (s *loadedUnits) binary(unit string) string {
	for line := range strings.SplitSeq(s.loaded[unit], "\n") {
		if command, ok := strings.CutPrefix(line, "ExecStart="); ok {
			return strings.Fields(command)[0]
		}
	}
	return ""
}

func TestRestartAfterHomebrewUpgradeStartsTheNewDaemonAndKeepsChats(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", "/a/narrower/shell")
	prefix := writeUpgradedHomebrew(t)
	path := writeUnit(t, ServiceName, strings.ReplaceAll(oldBossdUnit, "PREFIX", prefix))
	systemd := fakeSystemd(t)

	// `boss daemon restart` stops the running daemon before it restarts it.
	if err := platformStop(); err != nil {
		t.Fatalf("platformStop: %v", err)
	}
	if err := platformRestart(); err != nil {
		t.Fatalf("platformRestart: %v", err)
	}

	if want := []string{"stop " + ServiceName, "restart " + ServiceName}; !reflect.DeepEqual(systemd.calls, want) {
		t.Errorf("systemctl calls = %v, want %v", systemd.calls, want)
	}
	if got, want := systemd.binary(ServiceName), filepath.Join(prefix, "opt", "bossanova", "bin", "bossd"); got != want {
		t.Errorf("ExecStart = %q, want the path every later upgrade keeps, %q", got, want)
	}
	unit, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"OOMPolicy=continue", "CPUWeight=1000"} {
		if strings.Count(string(unit), "\n"+want+"\n") != 1 {
			t.Errorf("unit = %s\nwant one %s, so busy chats cannot starve or stop the daemon", unit, want)
		}
	}
	if got, _ := unitEnvironmentPath(string(unit)); got != "/only/in/the/install/shell:/usr/bin" {
		t.Errorf("unit PATH = %q; a restart must keep the PATH the install recorded", got)
	}
}

func TestStartAfterHomebrewUpgradeRepairsBothUnits(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	prefix := writeUpgradedHomebrew(t)
	writeUnit(t, ServiceName, strings.ReplaceAll(oldBossdUnit, "PREFIX", prefix))
	writeUnit(t, McpServiceName, strings.ReplaceAll(oldMcpUnit, "PREFIX", prefix))
	systemd := fakeSystemd(t)
	stubSocketReachableAfter(t, 1)

	mode, err := platformEnsureRunning(filepath.Join(t.TempDir(), "bossd.sock"))
	if err != nil {
		t.Fatalf("platformEnsureRunning: %v", err)
	}
	if mode != StartModeServiceManager {
		t.Errorf("StartMode = %v, want %v", mode, StartModeServiceManager)
	}
	if got, want := systemd.binary(McpServiceName), filepath.Join(prefix, "opt", "bossanova", "bin", "boss-mcp"); got != want {
		t.Errorf("MCP ExecStart = %q, want %q", got, want)
	}
}

func TestUninstallKeepsChats(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	prefix := writeUpgradedHomebrew(t)
	writeUnit(t, ServiceName, strings.ReplaceAll(oldBossdUnit, "PREFIX", prefix))
	systemd := fakeSystemd(t)
	if err := platformUninstall(); err != nil {
		t.Fatalf("platformUninstall: %v", err)
	}
	if want := []string{"disable " + ServiceName}; !reflect.DeepEqual(systemd.calls, want) {
		t.Errorf("systemctl calls = %v, want %v", systemd.calls, want)
	}
}

func TestRestartMovesTheMcpServerToTheUpgradedBinary(t *testing.T) {
	for _, tc := range []struct {
		name    string
		running func(prefix string) string
		pid     string
		want    []string
	}{
		{
			name:    "running the deleted version",
			running: func(p string) string { return p + "/Cellar/bossanova/1.0.0/bin/boss-mcp (deleted)" },
			pid:     "42",
			want:    []string{"restart " + ServiceName, "restart " + McpServiceName},
		},
		{
			name:    "already running the installed version",
			running: func(p string) string { return p + "/Cellar/bossanova/2.0.0/bin/boss-mcp" },
			pid:     "42",
			want:    []string{"restart " + ServiceName},
		},
		{
			name: "stopped by the operator",
			pid:  "0",
			want: []string{"restart " + ServiceName},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			prefix := writeUpgradedHomebrew(t)
			writeUnit(t, ServiceName, strings.ReplaceAll(oldBossdUnit, "PREFIX", prefix))
			mcpPath := writeUnit(t, McpServiceName, strings.ReplaceAll(oldMcpUnit, "PREFIX", prefix))
			systemd := fakeSystemd(t)
			systemd.mcpPID = tc.pid
			original := processExecutable
			t.Cleanup(func() { processExecutable = original })
			processExecutable = func(int) (string, error) { return tc.running(prefix), nil }

			if err := platformRestart(); err != nil {
				t.Fatalf("platformRestart: %v", err)
			}
			if !reflect.DeepEqual(systemd.calls, tc.want) {
				t.Errorf("systemctl calls = %v, want %v", systemd.calls, tc.want)
			}
			unit, err := os.ReadFile(mcpPath)
			if err != nil {
				t.Fatal(err)
			}
			if want := "ExecStart=" + prefix + "/opt/bossanova/bin/boss-mcp --http 127.0.0.1:9999\n"; !strings.Contains(string(unit), want) {
				t.Errorf("MCP unit = %s\nwant it to contain %q", unit, want)
			}
		})
	}
}

func TestRestartLeavesTheOperatorsOwnUnitChoicesAlone(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	bossd := filepath.Join(t.TempDir(), "bossd")
	if err := os.WriteFile(bossd, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	unit := "[Service]\nExecStart=" + bossd + "\nKillMode=mixed\nOOMPolicy=stop\nCPUWeight=50\n"
	path := writeUnit(t, ServiceName, unit)
	original := runSystemctl
	t.Cleanup(func() { runSystemctl = original })
	runSystemctl = func(...string) ([]byte, error) { return nil, nil }

	if err := platformRestart(); err != nil {
		t.Fatalf("platformRestart: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != unit {
		t.Errorf("unit rewritten to %q, want it unchanged", got)
	}
}

func TestRestartStillRunsWhenTheUnitCannotBeRefreshed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeUnit(t, ServiceName, "[Service]\nExecStart=/usr/bin/bossd\n")
	originalWarn := warnUnitRefreshFailed
	t.Cleanup(func() { warnUnitRefreshFailed = originalWarn })
	var warned error
	warnUnitRefreshFailed = func(_ string, err error) { warned = err }
	var restarted bool
	original := runSystemctl
	t.Cleanup(func() { runSystemctl = original })
	runSystemctl = func(args ...string) ([]byte, error) {
		if args[1] == "daemon-reload" {
			return []byte("no bus"), errors.New("exit status 1")
		}
		restarted = restarted || args[1] == "restart"
		return nil, nil
	}

	if err := platformRestart(); err != nil {
		t.Fatalf("platformRestart: %v", err)
	}
	if !restarted || warned == nil {
		t.Errorf("restarted = %v, warned = %v; want the restart to run and the failure to be reported", restarted, warned)
	}
}

func TestInstallWritesAUnitThatSurvivesTheNextUpgrade(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BOSS_DAEMON_SKIP_LAUNCHCTL", "1")
	prefix := writeUpgradedHomebrew(t)
	original := executablePath
	t.Cleanup(func() { executablePath = original })
	// Linux resolves the running binary through Homebrew's symlinks.
	executablePath = func() (string, error) {
		return filepath.Join(prefix, "Cellar", "bossanova", "2.0.0", "bin", "boss"), nil
	}

	bossd, err := ResolveBossdPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := platformInstall(bossd, false); err != nil {
		t.Fatalf("platformInstall: %v", err)
	}
	mcp, err := ResolveMcpPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := platformMcpInstall(mcp, DefaultMcpPort, false); err != nil {
		t.Fatalf("platformMcpInstall: %v", err)
	}
	systemd := fakeSystemd(t)
	for unit, name := range map[string]string{ServiceName: "bossd", McpServiceName: "boss-mcp"} {
		if got, want := systemd.binary(unit), filepath.Join(prefix, "opt", "bossanova", "bin", name); got != want {
			t.Errorf("%s ExecStart = %q, want %q", unit, got, want)
		}
	}
	if !strings.Contains(systemd.loaded[ServiceName], "\nKillMode=process\n") {
		t.Errorf("installed unit would kill running chats on restart:\n%s", systemd.loaded[ServiceName])
	}
	if unit := systemd.loaded[ServiceName]; addMissingDirectives(unit) != unit {
		t.Errorf("a fresh install lacks a line that a restart would add:\n%s", unit)
	}
}
