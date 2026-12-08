package skills

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

type SetupPRClient interface {
	OpenSetupPR(ctx context.Context, repoID string, includePaths []string) (*pb.OpenSetupPRResponse, error)
}

func (g *Group) runInitSetupPR(cmd *cobra.Command, asJSON bool, dir string, includes []string) error {
	if setupPR, _ := cmd.Flags().GetBool("setup-pr"); !setupPR {
		return errors.New("--include requires --setup-pr")
	}
	if err := validateInitProjectionFlags(cmd, "setup-pr", "include"); err != nil {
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
	resp, err := setupClient.OpenSetupPR(ctx, repo.GetId(), includes)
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
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), string(data)); err != nil {
			return err
		}
		return uncommittedIncludes(resp, includes)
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
	case pb.SetupPROutcome_SETUP_PR_OUTCOME_NEEDS_INCLUDES:
		line = fmt.Sprintf("Not updated: the setup pull request also carries %s; pass each with --include to keep it, or remove it from the checkout to drop it. Nothing was pushed.", strings.Join(resp.GetCarriedPaths(), ", "))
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
	return uncommittedIncludes(resp, includes)
}

// uncommittedIncludes fails a setup PR that left out an --include file. Git-ignored files are
// omitted with a warning; a bossd older than include_paths drops them all without one.
func uncommittedIncludes(resp *pb.OpenSetupPRResponse, includes []string) error {
	if resp.GetOutcome() == pb.SetupPROutcome_SETUP_PR_OUTCOME_NEEDS_INCLUDES {
		return nil
	}
	var missing []string
	for _, name := range includes {
		if !slices.Contains(resp.GetFilePaths(), name) {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("not committed to the setup branch: %s; a warning names any git-ignored file, otherwise bossd predates --include, so restart it and run again", strings.Join(missing, ", "))
}
