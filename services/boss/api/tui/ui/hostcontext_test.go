package ui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
)

// TestHostContextAccessorsFollowTheDestination pins the one switch every
// local-machine call site in the TUI consults. A regression here does not fail
// loudly — it makes attach shell out to the wrong machine's tmux and makes the
// transcript readers answer about a directory that does not exist — so the
// accessors are asserted directly rather than only through their callers.
func TestHostContextAccessorsFollowTheDestination(t *testing.T) {
	withHostDestination(t, "")
	if IsRemoteHost() {
		t.Fatal("isRemoteHost() = true with no --host destination, want false")
	}
	if got := RemoteHostDestination(); got != "" {
		t.Fatalf("remoteHostDestination() = %q with no --host destination, want empty", got)
	}

	withHostDestination(t, "deploy@bastion.example.com")
	if !IsRemoteHost() {
		t.Fatal("isRemoteHost() = false after SetHostDestination, want true")
	}
	if got := RemoteHostDestination(); got != "deploy@bastion.example.com" {
		t.Fatalf("remoteHostDestination() = %q, want the destination verbatim", got)
	}
}

func TestURLHostFromSSHDestination(t *testing.T) {
	cases := []struct{ destination, want string }{
		{"delta", "delta"}, {"  delta  ", "delta"}, {"deploy@delta", "delta"},
		{"deploy@delta.example.com", "delta.example.com"}, {"ssh://deploy@delta:2222", "delta"},
		{"ssh://[fe80::1]:22", "fe80::1"}, {"fe80::1", "fe80::1"}, {"[::1]", "::1"},
		{"a@b@delta", "delta"}, {"", ""}, {"  ", ""}, {"deploy@", ""},
		{"-oProxyCommand=x", ""}, {"del ta", ""}, {"delta/x", ""}, {"delta\x1b", ""},
		{"del\u00a0ta", ""}, {"delta\x7f", ""},
	}
	for _, tc := range cases {
		t.Run(tc.destination, func(t *testing.T) {
			if got := urlHostFromSSHDestination(tc.destination); got != tc.want {
				t.Errorf("host = %q, want %q", got, tc.want)
			}
		})
	}
}

func withHostDestination(t *testing.T, destination string) {
	t.Helper()
	previous := RemoteHostDestination()
	t.Cleanup(func() { SetHostDestination(previous) })
	SetHostDestination(destination)
}

func TestRPCErrorAndStatusDetailShowRosterUpgradeMessage(t *testing.T) {
	sentinelErr := rpcerr.New(rpcerr.FailedPrecondition, fmt.Errorf("%w: unknown kind %q", deviceroster.ErrUnknownEntryKind, "set_sealing"))
	legacyWireErr := rpcerr.New(rpcerr.FailedPrecondition, errors.New(`deviceroster: invalid entry: unknown kind "claimed_v2"`))

	for _, tc := range []struct {
		name       string
		exePath    string
		err        error
		wantRemedy string
	}{
		{name: "homebrew_sentinel", exePath: "/opt/homebrew/Cellar/bossanova/1.224.0/bin/boss", err: sentinelErr, wantRemedy: "Run 'brew upgrade bossanova' and 'boss daemon restart'."},
		{name: "dev_legacy", exePath: "/Users/alice/Code/bossanova/bin/boss", err: legacyWireErr, wantRemedy: "Rebuild and restart"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withHostDestination(t, "")
			restore := rpcerr.SetUpgradeInstallProbes(
				func() (string, error) { return tc.exePath, nil },
				func() bool { return false },
			)
			t.Cleanup(restore)

			for _, got := range []string{RPCErrorMessage(tc.err), RPCStatusDetail(tc.err)} {
				if !strings.Contains(got, rpcerr.DeviceRosterUpgradeHeadline) {
					t.Fatalf("message %q missing headline %q", got, rpcerr.DeviceRosterUpgradeHeadline)
				}
				if !strings.Contains(got, tc.wantRemedy) {
					t.Fatalf("message %q missing remedy %q", got, tc.wantRemedy)
				}
				if strings.Contains(got, "unknown kind") {
					t.Fatalf("message %q leaked raw unknown kind text", got)
				}
			}
			if IsJoinClaimedError(tc.err) {
				t.Fatalf("IsJoinClaimedError(%v) = true, want false for unknown entry kind", tc.err)
			}
		})
	}

	t.Run("remote_host_targets_remote_destination", func(t *testing.T) {
		withHostDestination(t, "deploy@bastion.example.com")
		restore := rpcerr.SetUpgradeInstallProbes(
			func() (string, error) {
				t.Fatal("remote --host error must not inspect local executable")
				return "", nil
			},
			func() bool {
				t.Fatal("remote --host error must not inspect local buildinfo")
				return false
			},
		)
		t.Cleanup(restore)

		for _, got := range []string{RPCErrorMessage(legacyWireErr), RPCStatusDetail(legacyWireErr)} {
			if strings.Contains(got, "on this machine") {
				t.Fatalf("remote message %q must not say 'on this machine'", got)
			}
			if !strings.Contains(got, "Upgrade Bossanova on deploy@bastion.example.com:") {
				t.Fatalf("remote message %q missing remote headline", got)
			}
			if !strings.Contains(got, "On deploy@bastion.example.com,") || !strings.Contains(got, "boss daemon restart") {
				t.Fatalf("remote message %q missing remote upgrade and restart remedy", got)
			}
		}
	})
}
