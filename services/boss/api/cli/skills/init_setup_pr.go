package skills

import (
	"context"
	"errors"
	"fmt"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

type SetupPRClient interface {
	OpenSetupPR(context.Context, string) (*pb.OpenSetupPRResponse, error)
}

func (g *Group) runInitSetupPR(cmd *cobra.Command, asJSON bool, dir string) error {
	if err := validateInitProjectionFlags(cmd, "setup-pr"); err != nil {
		return err
	}
	if remoteURL(cmd) != "" || hostDestination(cmd) != "" {
		return errors.New("--setup-pr is local only; --remote and --host are not supported")
	}
	repoDir, err := resolveInitShowDir(dir)
	if err != nil {
		return err
	}
	ctx := commandContext(cmd)
	main, err := MainCheckout(ctx, repoDir)
	if err != nil {
		return err
	}
	client, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	repo, err := FindInitRepo(ctx, client, main)
	if err != nil {
		return err
	}
	if repo == nil {
		return errors.New("not registered; run `boss init --register`")
	}
	setupClient, ok := client.(SetupPRClient)
	if !ok {
		return errors.New("setup PR is not supported by this client")
	}
	resp, err := setupClient.OpenSetupPR(ctx, repo.GetId())
	if err != nil {
		return err
	}
	if resp == nil {
		return errors.New("setup PR returned no response")
	}
	if asJSON {
		data, err := repoSetupProtoJSON.Marshal(resp)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
		return err
	}

	var line string
	switch resp.GetOutcome() {
	case pb.SetupPROutcome_SETUP_PR_OUTCOME_CREATED:
		line = fmt.Sprintf("Opened %s", resp.GetPrUrl())
	case pb.SetupPROutcome_SETUP_PR_OUTCOME_UPDATED:
		line = fmt.Sprintf("Updated %s", resp.GetPrUrl())
	case pb.SetupPROutcome_SETUP_PR_OUTCOME_CURRENT:
		line = fmt.Sprintf("%s already carries this setup", resp.GetPrUrl())
	case pb.SetupPROutcome_SETUP_PR_OUTCOME_UP_TO_DATE:
		line = fmt.Sprintf("Nothing to commit: %s already has this setup", repo.GetDefaultBaseBranch())
	default:
		return errors.New("unknown setup PR outcome")
	}
	if _, err := fmt.Fprintln(cmd.OutOrStdout(), line); err != nil {
		return err
	}
	for _, name := range resp.GetFilePaths() {
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), name); err != nil {
			return err
		}
	}
	for _, warning := range resp.GetWarnings() {
		if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s\n", warning); err != nil {
			return err
		}
	}
	return nil
}
