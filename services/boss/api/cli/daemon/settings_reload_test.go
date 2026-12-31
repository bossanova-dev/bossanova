package daemon

import (
	"reflect"
	"testing"

	daemon "github.com/recurser/boss/internal/daemonlife"
)

// The first launch in a new profile must stop that profile's daemon and leave
// every other one running, including the one the service manager runs for
// another profile (BOS-3110).
func TestSettingsReloadStopsOnlyThisProfilesDaemon(t *testing.T) {
	const ownPID = 200
	own := []string{"terminate-own", "socket-gone", "start"}
	for _, tc := range []struct {
		name   string
		status daemon.Status
		want   []string
	}{
		{"no service", daemon.Status{}, own},
		{"service runs another profile", daemon.Status{Installed: true, Running: true, PID: 100, PIDKnown: true}, own},
		{"service runs this profile", daemon.Status{Installed: true, Running: true, PID: ownPID, PIDKnown: true}, []string{"stop-service", "socket-gone", "start"}},
		{"service process unknown", daemon.Status{Installed: true, Running: true}, []string{"stop-service", "socket-gone", "start"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deps := newTestGroup()
			deps.restoreDaemonCommandStubs(t)
			appDataDir, socketPath := daemonRestartProfileFixture(t)
			deps.recordLiveStandaloneDaemon(t, appDataDir, socketPath, ownPID)
			deps.daemonStandaloneServed = func(*daemon.Status) bool { return false }

			var events []string
			record := func(event string) { events = append(events, event) }
			deps.defaultSocketPath = func() (string, error) { return socketPath, nil }
			deps.daemonGetStatus = func() (*daemon.Status, error) { return &tc.status, nil }
			deps.daemonStop = func() error { record("stop-service"); return nil }
			deps.terminateAllBossdProcesses = func() (int, error) {
				t.Error("stopped every bossd the user runs")
				return 0, nil
			}
			deps.terminateStandaloneCurrentProfile = func(profile daemonProfile) (int, error) {
				if profile.AppDataDir != appDataDir {
					t.Errorf("stopped the daemon of %s, want %s", profile.AppDataDir, appDataDir)
				}
				record("terminate-own")
				return 1, nil
			}
			deps.waitForDaemonSocketGone = func(string) bool { record("socket-gone"); return true }
			deps.waitForStandaloneBossdExit = func(string) bool { return true }
			deps.daemonEnsureRunning = func(string) error { record("start"); return nil }

			if err := deps.RestartReachableForSettingsReload(socketPath); err != nil {
				t.Fatalf("RestartReachableForSettingsReload: %v", err)
			}
			if !reflect.DeepEqual(events, tc.want) {
				t.Fatalf("events = %v, want %v", events, tc.want)
			}
		})
	}
}
