package daemon

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/recurser/boss/api/cli/cliutil"
	"github.com/recurser/bossalib/contract/cloud/freetier"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

// ErrNotLoggedIn wraps the failure to reach the account's machines.
var ErrNotLoggedIn = errors.New("removing a machine needs a cloud login: run 'boss login' first")

// CloudClient is the account surface `boss daemon remove` needs.
type CloudClient interface {
	GetCloudAccessStatus(context.Context) (*pb.CloudAccessStatus, error)
	ListDaemons(ctx context.Context, organizationID string) ([]*pb.DaemonInfo, error)
	RemoveDaemon(ctx context.Context, daemonID string) error
}

func (deps *Group) removeCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "remove <machine>",
		Short: "Remove a machine from your account, by name or id",
		Long: "Remove a machine from your account, by name or id.\n\n" +
			"The machine is signed out of the cloud and gives up its place on the Free plan. " +
			"Work on it keeps running. Run 'boss login' on it to add it again.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return deps.runDaemonRemove(cmd, args[0])
		},
	}
	c.Flags().Bool("yes", false, "Remove without asking for confirmation")
	return c
}

func (deps *Group) runDaemonRemove(cmd *cobra.Command, ref string) error {
	yes, _ := cmd.Flags().GetBool("yes")
	if !yes && !deps.stdinIsTerminal() {
		return cliutil.CodedError(cliutil.CodeConfirmationRequired,
			errors.New("daemon remove: pass --yes to remove without a confirmation prompt (no terminal to prompt on)"))
	}
	cloud, err := deps.newCloudClient(cmd)
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	status, statusErr := cloud.GetCloudAccessStatus(ctx)
	connected, connectedErr := cloud.ListDaemons(ctx, "")
	list, err := freetier.ReadMachines(status.GetDaemons(), statusErr, connected, connectedErr)
	if err != nil {
		return err
	}
	machine, err := list.Find(ref)
	if err != nil {
		return err
	}
	// Said before the prompt: a name may also belong to a machine not read.
	if list.Unread != nil {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %v\n", list.Unread)
	}
	if !yes && !confirmRemove(cmd, machine) {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Cancelled.")
		return nil
	}
	if err := cloud.RemoveDaemon(ctx, machine.ID); err != nil {
		return fmt.Errorf("remove %s: %w", machine.Label(), err)
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Removed %s. Run 'boss login' on it to add it again.\n", machine.Label())
	return nil
}

func confirmRemove(cmd *cobra.Command, machine freetier.Machine) bool {
	_, _ = fmt.Fprintf(cmd.OutOrStdout(),
		"Remove %s (%s)? It is signed out of the cloud; work on it keeps running. [y/N] ", machine.Label(), machine.ID)
	answer, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	a := strings.TrimSpace(answer)
	return a == "y" || a == "Y"
}
