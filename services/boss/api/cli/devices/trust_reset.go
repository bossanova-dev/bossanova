package devices

import (
	"errors"
	"fmt"
	"strings"

	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

func (g *group) trustResetCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "trust-reset",
		Short: "Trust a reset of this account's devices after comparing the new device's fingerprint",
		Args:  cobra.NoArgs,
		RunE:  g.trustReset,
	}
	cmd.Flags().String("fingerprint", "", "Fingerprint of the device that reset the account, as shown on that device")
	return cmd
}

func (g *group) trustReset(cmd *cobra.Command, _ []string) error {
	fingerprint, _ := cmd.Flags().GetString("fingerprint")
	if strings.TrimSpace(fingerprint) == "" {
		return errors.New("--fingerprint is required: compare it on the device that reset this account (on a computer, " + fingerprintCommandPath + " prints it)")
	}
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	resp, err := c.TrustRosterReset(cmd.Context(), &pb.TrustRosterResetRequest{Fingerprint: fingerprint})
	if err != nil {
		return formatRosterUpgradeError(cmd, err)
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Trusted the reset of %s. The reset removed this machine's daemon from your devices, and it cannot rejoin with its current identity; manage your devices from the device that made the reset.\n", timestamp(resp.GetResetAt()))
	return err
}

// writeResetNotice tells the user, before anything else, that the account's
// roster was reset past this daemon's pin and how to trust it.
func writeResetNotice(cmd *cobra.Command, v *pb.ListRosterDevicesResponse) error {
	if v.GetPendingResetFingerprint() == "" {
		return nil
	}
	notice := deviceroster.ResetNotice(v.GetPendingResetAt().AsTime(), deviceroster.DeviceKind(v.GetPendingResetDeviceKind()), v.GetPendingResetFingerprint())
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s\n\n", notice)
	return err
}
