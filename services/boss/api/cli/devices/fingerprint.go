package devices

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/recurser/boss/api/cli/cliutil"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/spf13/cobra"
)

// fingerprintCommandPath is the one command a person compares a computer with.
const fingerprintCommandPath = "boss devices fingerprint"

var (
	errOwnFingerprintUnread = errors.New("could not read this computer's fingerprint. Check that the daemon runs (boss daemon status), that this computer is online and that it is signed in to Bossanova Cloud (boss login), then try again")
	errOwnFingerprintUnsent = errors.New("the daemon on this computer sent no fingerprint. Update boss (boss upgrade), restart the daemon (boss daemon restart), then try again")
)

func (g *group) fingerprintCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "fingerprint",
		Short: "Print this computer's own fingerprint, to compare when you confirm it on another device",
		Args:  cobra.NoArgs,
		RunE:  g.fingerprint,
	}
	cmd.Flags().Bool(cliutil.JSONFlagName, false, "Emit JSON instead of text")
	return cmd
}

// fingerprint prints nothing the cloud can choose: no roster row, name or status, and no error's own
// text, since a daemon error can quote the cloud's.
func (g *group) fingerprint(cmd *cobra.Command, _ []string) error {
	for _, flag := range []string{"host", "remote"} {
		if elsewhere, _ := cmd.Root().Flags().GetString(flag); elsewhere != "" {
			return fmt.Errorf("%s prints the fingerprint of the computer it runs on; run it on the computer you want to confirm, without --%s", fingerprintCommandPath, flag)
		}
	}
	c, err := g.newClient(cmd)
	if err != nil {
		return errOwnFingerprintUnread
	}
	v, err := c.ListRosterDevices(cmd.Context())
	if err != nil {
		return errOwnFingerprintUnread
	}
	own := deviceroster.DisplayText(v.GetOwnFingerprint())
	if own == "" {
		return errOwnFingerprintUnsent
	}
	if asJSON, _ := cmd.Flags().GetBool(cliutil.JSONFlagName); asJSON {
		return json.NewEncoder(cmd.OutOrStdout()).Encode(struct {
			OwnFingerprint string `json:"own_fingerprint"`
		}{own})
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), "This computer's fingerprint: "+own)
	return err
}
