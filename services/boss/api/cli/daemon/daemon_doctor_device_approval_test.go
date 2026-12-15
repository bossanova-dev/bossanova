package daemon

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestDoctorDeviceApprovalReportsTheDaemonsOwnWait(t *testing.T) {
	const waitingMessage = "waiting for approval from another device, code 123456"
	for _, tc := range []struct {
		name      string
		roster    *pb.ListRosterDevicesResponse
		probeErr  error
		unhealthy bool
		want      []string
		absent    []string
	}{
		{
			name:   "waiting is informational and names where to approve",
			roster: &pb.ListRosterDevicesResponse{MembershipStatus: "not-member", ApprovalWait: &pb.DeviceApprovalWait{State: "waiting", Code: "123456", Message: waitingMessage}},
			want:   []string{"device approval: " + waitingMessage + "\n", "Devices"},
		},
		{
			name:      "declined fails doctor and names the manual request",
			roster:    &pb.ListRosterDevicesResponse{MembershipStatus: "not-member", ApprovalWait: &pb.DeviceApprovalWait{State: "declined", Message: "approval was declined on another device"}},
			unhealthy: true,
			want:      []string{"device approval: approval was declined on another device\n", "boss devices request"},
		},
		{
			name:   "revoked is informational",
			roster: &pb.ListRosterDevicesResponse{MembershipStatus: "not-member", ApprovalWait: &pb.DeviceApprovalWait{State: "revoked", Message: "this device was removed from the roster"}},
			want:   []string{"device approval: this device was removed from the roster\n"},
			absent: []string{"boss devices request"},
		},
		{
			name:   "terminal controls in the daemon's message are removed",
			roster: &pb.ListRosterDevicesResponse{ApprovalWait: &pb.DeviceApprovalWait{State: "waiting", Message: "waiting\x1b[2J for\u202e approval\ncode 1"}},
			want:   []string{"device approval: waiting [2J for approval code 1\n"},
			absent: []string{"\x1b", "\u202e"},
		},
		{
			name:   "a member reports ok",
			roster: &pb.ListRosterDevicesResponse{MembershipStatus: "member"},
			want:   []string{"device approval: ok"},
		},
		{
			name:   "no wait and no membership says nothing",
			roster: &pb.ListRosterDevicesResponse{MembershipStatus: "unverified"},
			absent: []string{"device approval:"},
		},
		{
			name:     "an old daemon degrades to unknown",
			probeErr: connect.NewError(connect.CodeUnimplemented, errors.New("old daemon")),
			want:     []string{"device approval: unknown"},
		},
		{
			name:     "a local-only daemon is not configured",
			probeErr: rpcerr.New(rpcerr.Unavailable, errors.New(deviceRosterNotConfiguredMessage)),
			want:     []string{"device approval: not configured (local-only daemon)"},
		},
		{
			name:     "other errors degrade to unknown without leaking",
			probeErr: errors.New("secret roster failure"),
			want:     []string{"device approval: unknown"},
			absent:   []string{"secret roster failure"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deps := newTestGroup()
			output, cmd := deps.newLinuxDaemonDoctorRun(t)
			deps.stubRevisionDriftProbes(t, descendantRevisionDrift(), descendantRevisionDrift())
			calls := 0
			deps.rosterDevices = func(ctx context.Context) (*pb.ListRosterDevicesResponse, error) {
				calls++
				if _, ok := ctx.Deadline(); !ok {
					t.Fatal("probe has no bounded deadline")
				}
				return tc.roster, tc.probeErr
			}
			err := deps.runDaemonDoctor(cmd)
			if tc.unhealthy {
				if !errors.Is(err, errDaemonDoctorUnhealthy) {
					t.Fatalf("error = %v, want unhealthy; output:\n%s", err, output)
				}
			} else if err != nil {
				t.Fatalf("error = %v; output:\n%s", err, output)
			}
			if calls != 1 {
				t.Fatalf("probe calls = %d, want 1", calls)
			}
			for _, want := range tc.want {
				if !strings.Contains(output.String(), want) {
					t.Errorf("missing %q in output:\n%s", want, output)
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(output.String(), absent) {
					t.Errorf("unexpected %q in output:\n%s", absent, output)
				}
			}
		})
	}
}

func TestDoctorDeviceApprovalUnknownEntryKindShowsUpgradeMessage(t *testing.T) {
	sentinelErr := rpcerr.New(rpcerr.FailedPrecondition, fmt.Errorf("%w: unknown kind %q", deviceroster.ErrUnknownEntryKind, "set_sealing"))
	legacyWireErr := rpcerr.New(rpcerr.FailedPrecondition, errors.New(`deviceroster: invalid entry: unknown kind "set_sealing"`))

	for _, tc := range []struct {
		name       string
		exePath    string
		probeErr   error
		wantRemedy string
	}{
		{name: "homebrew_sentinel", exePath: "/opt/homebrew/Cellar/bossanova/1.224.0/bin/boss", probeErr: sentinelErr, wantRemedy: "  Run 'brew upgrade bossanova' and 'boss daemon restart'.\n"},
		{name: "homebrew_legacy", exePath: "/opt/homebrew/Cellar/bossanova/1.224.0/bin/boss", probeErr: legacyWireErr, wantRemedy: "  Run 'brew upgrade bossanova' and 'boss daemon restart'.\n"},
		{name: "dev_build_sentinel", exePath: "/Users/alice/Code/bossanova/bin/boss", probeErr: sentinelErr, wantRemedy: "  Rebuild and restart Bossanova"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			restore := rpcerr.SetUpgradeInstallProbes(
				func() (string, error) { return tc.exePath, nil },
				func() bool { return false },
			)
			t.Cleanup(restore)

			deps := newTestGroup()
			output, cmd := deps.newLinuxDaemonDoctorRun(t)
			deps.stubRevisionDriftProbes(t, descendantRevisionDrift(), descendantRevisionDrift())
			deps.rosterDevices = func(context.Context) (*pb.ListRosterDevicesResponse, error) {
				return nil, tc.probeErr
			}

			err := deps.runDaemonDoctor(cmd)
			if !errors.Is(err, errDaemonDoctorUnhealthy) {
				t.Fatalf("error = %v, want unhealthy; output:\n%s", err, output)
			}
			got := output.String()
			wantLine := "device approval: not ready — " + rpcerr.DeviceRosterUpgradeHeadline + "\n"
			if !strings.Contains(got, wantLine) {
				t.Fatalf("output missing %q:\n%s", wantLine, got)
			}
			if !strings.Contains(got, tc.wantRemedy) {
				t.Fatalf("output missing remedy %q:\n%s", tc.wantRemedy, got)
			}
			if strings.Contains(got, "unknown kind") {
				t.Fatalf("output leaked raw unknown kind text:\n%s", got)
			}
		})
	}
}
