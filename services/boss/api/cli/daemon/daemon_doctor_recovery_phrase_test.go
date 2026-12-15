package daemon

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/recurser/boss/internal/domain/rpcerr"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestDoctorWarnsWhenRecoveryPhraseMissing_DeviceRoster_AC301903(t *testing.T) {
	for _, tc := range []struct {
		name   string
		roster *pb.ListRosterDevicesResponse
		err    error
		want   string
	}{
		{name: "missing", roster: &pb.ListRosterDevicesResponse{MembershipStatus: "member"}, want: recoveryPhraseMissingLine},
		{name: "set", roster: &pb.ListRosterDevicesResponse{MembershipStatus: "member", HasRecoveryKey: true}, want: "recovery phrase: ok"},
		{name: "not member", roster: &pb.ListRosterDevicesResponse{MembershipStatus: "not-member"}, want: "recovery phrase: not applicable (this daemon is not on your device roster yet)"},
		{name: "no roster", err: rpcerr.New(rpcerr.Unavailable, errors.New("device roster unavailable")), want: "recovery phrase: not applicable (no device roster"},
		{name: "old daemon", err: rpcerr.New(rpcerr.Unimplemented, errors.New("old")), want: "recovery phrase: unknown — this daemon predates the check"},
		{name: "failure", err: errors.New("secret roster failure"), want: "recovery phrase: unknown — could not read the device roster"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deps := newTestGroup()
			output, cmd := deps.newLinuxDaemonDoctorRun(t)
			deps.stubRevisionDriftProbes(t, descendantRevisionDrift(), descendantRevisionDrift())
			deps.rosterDevices = func(ctx context.Context) (*pb.ListRosterDevicesResponse, error) {
				if _, ok := ctx.Deadline(); !ok {
					t.Fatal("roster probe has no bounded deadline")
				}
				return tc.roster, tc.err
			}
			if err := deps.runDaemonDoctor(cmd); err != nil {
				t.Fatalf("a recovery phrase state must not fail doctor: %v\n%s", err, output)
			}
			if !strings.Contains(output.String(), tc.want) {
				t.Fatalf("missing %q in output:\n%s", tc.want, output)
			}
			if strings.Contains(output.String(), "secret roster failure") {
				t.Fatal("probe error leaked into output")
			}
			missing := strings.Contains(output.String(), "'boss devices recovery setup'")
			if missing != (tc.name == "missing") {
				t.Fatalf("setup command shown = %t for %s:\n%s", missing, tc.name, output)
			}
		})
	}
}
