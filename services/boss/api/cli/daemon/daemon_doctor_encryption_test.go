package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

func TestDoctorReportsEncryptionProblemsWithRemedies_TerminalEncryption_AC301303(t *testing.T) {
	deps := newTestGroup()
	deps.encryptionStatus = func(context.Context) (*pb.GetEncryptionStatusResponse, error) {
		return &pb.GetEncryptionStatusResponse{IsAvailable: true, DeviceRosterState: "member", Problems: []*pb.EncryptionProblem{
			{Component: "content-keys", ScopeKind: "organization", ScopeId: "org_1", Message: "no device can hold this organization's key", Remedy: "One owner runs 'boss org roster found'."},
			{Component: "device-roster", Message: "device roster sync failed: boom\x1b[2J", Remedy: "Run 'boss daemon restart'."},
		}}, nil
	}
	var out bytes.Buffer
	if !deps.reportDaemonEncryption(context.Background(), &out, &cobra.Command{}) {
		t.Fatal("encryption problems did not fail doctor")
	}
	got := out.String()
	for _, want := range []string{
		"encryption: not ready",
		"  content keys (organization org_1): no device can hold this organization's key\n",
		"    remedy: One owner runs 'boss org roster found'.\n",
		"  device roster: device roster sync failed: boom",
		"    remedy: Run 'boss daemon restart'.\n",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("doctor output lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "\x1b") {
		t.Fatalf("doctor echoed a terminal escape: %q", got)
	}
}

func TestDoctorEncryptionAdvisoryStates(t *testing.T) {
	cases := map[string]struct {
		status *pb.GetEncryptionStatusResponse
		err    error
		want   string
	}{
		"ready":      {status: &pb.GetEncryptionStatusResponse{IsAvailable: true}, want: "encryption: ok"},
		"local-only": {status: &pb.GetEncryptionStatusResponse{}, want: "not configured"},
		"old daemon": {err: rpcerr.New(rpcerr.Unimplemented, errors.New("unimplemented")), want: "predates the check"},
		"down":       {err: errors.New("dial unix: no such file"), want: "could not check"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			deps := newTestGroup()
			deps.encryptionStatus = func(context.Context) (*pb.GetEncryptionStatusResponse, error) { return tc.status, tc.err }
			var out bytes.Buffer
			if deps.reportDaemonEncryption(context.Background(), &out, &cobra.Command{}) {
				t.Fatalf("%s failed doctor", name)
			}
			if !strings.Contains(out.String(), tc.want) {
				t.Fatalf("output %q lacks %q", out.String(), tc.want)
			}
		})
	}
}

func TestDoctorEncryptionUnknownEntryKindShowsUpgradeMessage(t *testing.T) {
	sentinelErr := rpcerr.New(rpcerr.FailedPrecondition, fmt.Errorf("%w: unknown kind %q", deviceroster.ErrUnknownEntryKind, "set_sealing"))
	legacyWireErr := rpcerr.New(rpcerr.FailedPrecondition, errors.New(`deviceroster: invalid entry: unknown kind "set_sealing"`))

	for _, tc := range []struct {
		name       string
		exePath    string
		status     *pb.GetEncryptionStatusResponse
		err        error
		wantLines  []string
		wantRemedy string
	}{
		{
			name:       "probe_error_homebrew_sentinel",
			exePath:    "/opt/homebrew/Cellar/bossanova/1.224.0/bin/boss",
			err:        sentinelErr,
			wantLines:  []string{"encryption: not ready — " + rpcerr.DeviceRosterUpgradeHeadline},
			wantRemedy: "brew upgrade bossanova",
		},
		{
			name:       "probe_error_dev_legacy",
			exePath:    "/Users/alice/Code/bossanova/bin/boss",
			err:        legacyWireErr,
			wantLines:  []string{"encryption: not ready — " + rpcerr.DeviceRosterUpgradeHeadline},
			wantRemedy: "Rebuild and restart",
		},
		{
			name:    "older_bossd_raw_device_problem_normalized_homebrew",
			exePath: "/opt/homebrew/Cellar/bossanova/1.224.0/bin/boss",
			status: &pb.GetEncryptionStatusResponse{
				IsAvailable: true,
				Problems: []*pb.EncryptionProblem{
					{
						Component: "device-roster",
						Message:   `device roster sync failed: deviceroster: invalid entry: unknown kind "set_sealing"`,
						Remedy:    "Run 'boss daemon restart'.",
					},
				},
			},
			wantLines:  []string{"  device roster: " + rpcerr.DeviceRosterUpgradeHeadline},
			wantRemedy: "    remedy: Run 'brew upgrade bossanova' and 'boss daemon restart'.",
		},
		{
			name:    "older_bossd_raw_org_problem_normalized_dev",
			exePath: "/Users/alice/Code/bossanova/bin/boss",
			status: &pb.GetEncryptionStatusResponse{
				IsAvailable: true,
				Problems: []*pb.EncryptionProblem{
					{
						Component: "organization-roster",
						ScopeKind: "organization",
						ScopeId:   "org_1",
						Message:   `organization roster not verified: orgroster: invalid entry (seq 2: unknown kind "future_org")`,
						Remedy:    "Run 'boss daemon restart'.",
					},
				},
			},
			wantLines:  []string{"  organization roster (organization org_1): " + rpcerr.OrganizationRosterUpgradeHeadline},
			wantRemedy: "    remedy: Rebuild and restart",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			restore := rpcerr.SetUpgradeInstallProbes(
				func() (string, error) { return tc.exePath, nil },
				func() bool { return false },
			)
			t.Cleanup(restore)

			deps := newTestGroup()
			deps.encryptionStatus = func(context.Context) (*pb.GetEncryptionStatusResponse, error) {
				return tc.status, tc.err
			}
			var out bytes.Buffer
			if !deps.reportDaemonEncryption(context.Background(), &out, &cobra.Command{}) {
				t.Fatalf("%s did not fail doctor; output:\n%s", tc.name, out.String())
			}
			got := out.String()
			for _, want := range tc.wantLines {
				if !strings.Contains(got, want) {
					t.Fatalf("output missing %q:\n%s", want, got)
				}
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
