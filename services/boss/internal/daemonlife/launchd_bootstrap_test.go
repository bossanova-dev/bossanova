//go:build darwin

package daemonlife

import "testing"

// The first start after an upgrade boots out the running server, and launchd
// refuses to load the job again until it has let go of the old one.
func TestPlatformMcpStartRetriesTransientBootstrapFailure(t *testing.T) {
	prepareRestartEnvironment(t)
	bootstraps := 0
	stubRestartLaunchctl(t, func(args []string) ([]byte, error) {
		if args[0] != "bootstrap" {
			return nil, nil
		}
		bootstraps++
		if bootstraps == 1 {
			return []byte("Bootstrap failed: 5: Input/output error"), fakeExitError(t, 5)
		}
		return nil, nil
	})

	if err := platformMcpStart(); err != nil {
		t.Fatalf("platformMcpStart after a transient bootstrap failure = %v, want nil", err)
	}
	if bootstraps != 2 {
		t.Fatalf("bootstrap invocations = %d, want 2 (one failure, one success)", bootstraps)
	}
}
