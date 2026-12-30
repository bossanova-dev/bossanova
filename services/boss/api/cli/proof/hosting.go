package proof

import (
	"fmt"
	"io"
	"time"

	"github.com/recurser/boss/api/cli/cliutil"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

const orgFlagUsage = "Organization id (default: your only organization; required when you belong to several)"

func (g *Group) hostingCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "hosting",
		Short: "Show or change whether your organization hosts review pages",
		Long: "Show or change whether Bossanova hosts your organization's review pages.\n" +
			"Hosted pages are stored encrypted for a limited time; only an organization owner can turn hosting on or off.\n" +
			"Who can view is changed on the organization's Review pages settings page.",
	}
	cmd.AddCommand(
		g.hostingSubcmd("status", "Show whether proof hosting is on, who turned it off, and who can view", nil),
		g.hostingSubcmd("on", "Turn proof hosting on for your organization (owner only)", ptr(true)),
		g.hostingSubcmd("off", "Turn proof hosting off for your organization (owner only)", ptr(false)),
	)
	return cmd
}

func (g *Group) hostingSubcmd(use, short string, set *bool) *cobra.Command {
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return g.runHosting(cmd, set)
		},
	}
	cmd.Flags().String("org", "", orgFlagUsage)
	return cmd
}

func (g *Group) runHosting(cmd *cobra.Command, set *bool) error {
	client, err := g.options.HostingClient(cmd)
	if err != nil {
		return err
	}
	orgID, err := cliutil.ResolveOrganizationID(cmd, client)
	if err != nil {
		return err
	}
	var hosting *pb.OrganizationProofHosting
	if set == nil {
		hosting, err = client.GetOrganizationProofHosting(cmd.Context(), orgID)
	} else {
		hosting, err = client.SetOrganizationProofHosting(cmd.Context(), orgID, *set)
	}
	if err != nil {
		return fmt.Errorf("proof hosting for organization %s: %w", orgID, err)
	}
	writeHosting(cmd.OutOrStdout(), hosting)
	return nil
}

func writeHosting(out io.Writer, hosting *pb.OrganizationProofHosting) {
	if hosting.GetIsEnabled() {
		_, _ = fmt.Fprintln(out, "Proof hosting: on")
	} else {
		line := "Proof hosting: off"
		if by := hosting.GetDisabledByUserId(); by != "" {
			line += " (turned off by user " + by
			if at := hosting.GetDisabledAt(); at != nil {
				line += " at " + at.AsTime().UTC().Format(time.RFC3339)
			}
			line += ")"
		} else if at := hosting.GetDisabledAt(); at != nil {
			line += " (turned off at " + at.AsTime().UTC().Format(time.RFC3339) + ")"
		}
		_, _ = fmt.Fprintln(out, line)
	}
	viewers := "organization members"
	if hosting.GetIsLinkSharingEnabled() {
		viewers = "anyone with the link"
	}
	_, _ = fmt.Fprintf(out, "Who can view: %s\n", viewers)
}

func ptr[T any](v T) *T { return &v }
