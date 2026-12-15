package daemon

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/recurser/boss/internal/domain/rpcerr"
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
