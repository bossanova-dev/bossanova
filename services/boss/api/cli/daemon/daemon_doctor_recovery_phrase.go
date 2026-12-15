package daemon

import (
	"context"
	"fmt"
	"io"

	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/recurser/boss/internal/recoveryflow"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

// recoveryPhraseMissingLine is doctor's warning for a verified roster with no
// recovery key. It names the command that fixes it.
const recoveryPhraseMissingLine = "recovery phrase: warning — not set up; losing every device would lock you out of your encrypted sessions for good. Run '" + recoveryflow.SetupCommand + "'"

// reportDaemonRecoveryPhrase warns when this daemon's verified roster has no
// recovery key. It is advisory: a missing phrase is a risk, not a broken
// daemon, so it never changes doctor's exit status.
func reportDaemonRecoveryPhrase(out io.Writer, read doctorRoster) {
	roster, err := read.roster, read.err
	switch {
	case rpcerr.KindOf(err) == rpcerr.Unavailable:
		_, _ = fmt.Fprintln(out, "recovery phrase: not applicable (no device roster; connect to Bossanova Cloud)")
	case err != nil && daemonAuthCheckUnsupported(err):
		_, _ = fmt.Fprintln(out, "recovery phrase: unknown — this daemon predates the check; upgrade it and run 'boss daemon restart'")
	case err != nil:
		_, _ = fmt.Fprintln(out, "recovery phrase: unknown — could not read the device roster")
	case recoveryflow.Needed(roster):
		_, _ = fmt.Fprintln(out, recoveryPhraseMissingLine)
	case roster.GetHasRecoveryKey():
		_, _ = fmt.Fprintln(out, "recovery phrase: ok")
	default:
		_, _ = fmt.Fprintln(out, "recovery phrase: not applicable (this daemon is not on your device roster yet)")
	}
}

// doctorRoster is the one device-roster read a doctor run shares between the
// checks that report on it.
type doctorRoster struct {
	roster *pb.ListRosterDevicesResponse
	err    error
}

func (deps *Group) readDoctorRoster(ctx context.Context, cmd *cobra.Command) doctorRoster {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, recoveryflow.ListTimeout)
	defer cancel()
	roster, err := deps.probeRosterDevices(ctx, cmd)
	return doctorRoster{roster: roster, err: err}
}

func (deps *Group) probeRosterDevices(ctx context.Context, cmd *cobra.Command) (*pb.ListRosterDevicesResponse, error) {
	if deps.rosterDevices != nil {
		return deps.rosterDevices(ctx)
	}
	c, err := deps.newClient(cmd)
	if err != nil {
		return nil, err
	}
	return c.ListRosterDevices(ctx)
}
