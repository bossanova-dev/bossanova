package devices

import (
	"context"
	"fmt"

	"github.com/recurser/boss/api/cli/cliutil"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

// ListClient reads the daemon’s verified roster without granting trust mutation.
type ListClient interface {
	ListRosterDevices(context.Context) (*pb.ListRosterDevicesResponse, error)
}

// Deprecated preserves old command paths while routing readers to the verified roster.
func Deprecated(name, oldPath string, factory cliutil.ClientFactory[ListClient]) *cobra.Command {
	root := &cobra.Command{Use: name, Short: "Deprecated; use boss devices"}
	for _, name := range []string{"list", "ls", "status"} {
		cmd := &cobra.Command{Use: name, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "%s is deprecated; use boss devices list.\n", oldPath); err != nil {
				return err
			}
			client, err := factory(cmd)
			if err != nil {
				return err
			}
			response, err := client.ListRosterDevices(cmd.Context())
			if err != nil {
				return err
			}
			return writeList(cmd, response)
		}}
		cmd.Flags().Bool(cliutil.JSONFlagName, false, "Emit JSON instead of a table")
		root.AddCommand(cmd)
	}
	for _, action := range []string{"approve", "revoke"} {
		cmd := &cobra.Command{Use: action, Args: cobra.ArbitraryArgs, RunE: func(*cobra.Command, []string) error {
			return fmt.Errorf("%s %s is deprecated; use boss devices %s", oldPath, action, action)
		}}
		cmd.Flags().String("fingerprint", "", "Deprecated")
		cmd.Flags().Bool(cliutil.JSONFlagName, false, "Deprecated")
		root.AddCommand(cmd)
	}
	return root
}
