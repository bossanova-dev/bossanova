package daemon

import (
	"context"
	"fmt"
	"io"

	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/spf13/cobra"
)

// The daemon's own sentence for requireRoster; doctor reads it as a local-only
// daemon rather than as a failed check.
const deviceRosterNotConfiguredMessage = "device roster unavailable; connect to Bossanova Cloud"

// reportDaemonDeviceChecks runs both device checks so neither hides the other.
func (deps *Group) reportDaemonDeviceChecks(ctx context.Context, out io.Writer, cmd *cobra.Command, roster doctorRoster) bool {
	credentialUnhealthy := deps.reportDaemonCredentialDevices(ctx, out, cmd)
	approvalUnhealthy := reportDaemonDeviceApproval(out, roster)
	return credentialUnhealthy || approvalUnhealthy
}

// reportDaemonDeviceApproval reports this daemon's own request to join the
// device roster, in the daemon's words. Only a declined request fails doctor:
// a waiting one resolves when someone approves it, and a revoked one is a
// decision the user already made.
func reportDaemonDeviceApproval(out io.Writer, read doctorRoster) bool {
	roster, err := read.roster, read.err
	if headline, ok := rpcerr.RosterUpgradeHeadline(err); ok {
		_, _ = fmt.Fprintf(out, "device approval: not ready — %s\n", headline)
		_, _ = fmt.Fprintf(out, "  %s\n", rpcerr.RosterUpgradeRemedy())
		return true
	}
	switch {
	case rpcerr.KindOf(err) == rpcerr.Unavailable && rpcerr.Message(err) == deviceRosterNotConfiguredMessage:
		_, _ = fmt.Fprintln(out, "device approval: not configured (local-only daemon)")
		return false
	case err != nil && daemonAuthCheckUnsupported(err):
		_, _ = fmt.Fprintln(out, "device approval: unknown — this daemon predates the check; upgrade it and run 'boss daemon restart'")
		return false
	case err != nil:
		_, _ = fmt.Fprintln(out, "device approval: unknown — could not read the device roster")
		return false
	}
	wait := roster.GetApprovalWait()
	if wait == nil {
		if roster.GetMembershipStatus() == "member" {
			_, _ = fmt.Fprintln(out, "device approval: ok — this machine is a trusted device")
		}
		return false
	}
	_, _ = fmt.Fprintf(out, "device approval: %s\n", daemonDoctorFieldOr(wait.GetMessage(), daemonDoctorFieldOr(wait.GetState(), "unknown")))
	switch wait.GetState() {
	case "waiting":
		_, _ = fmt.Fprintln(out, "  approve this machine in Devices on a device you already use (TUI, Mac app or web)")
	case "declined":
		_, _ = fmt.Fprintln(out, "  to ask again, run 'boss devices request'")
		return true
	}
	return false
}
